// Copyright (c) 2015-2021 MinIO, Inc.
//
// This file is part of MinIO Object Storage stack
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>.

package cmd

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/minio/minio/internal/amztime"
	"github.com/minio/minio/internal/auth"
	objectlock "github.com/minio/minio/internal/bucket/object/lock"
	"github.com/minio/minio/internal/bucket/replication"
	xhttp "github.com/minio/minio/internal/http"
	"github.com/minio/minio/internal/logger"
	"github.com/minio/pkg/v3/policy"
)

// BucketObjectLockSys - map of bucket and retention configuration.
type BucketObjectLockSys struct{}

// Get - Get retention configuration.
func (sys *BucketObjectLockSys) Get(bucketName string) (r objectlock.Retention, err error) {
	config, _, err := globalBucketMetadataSys.GetObjectLockConfig(bucketName)
	if err != nil {
		if errors.Is(err, BucketObjectLockConfigNotFound{Bucket: bucketName}) {
			return r, nil
		}
		if errors.Is(err, errInvalidArgument) {
			return r, err
		}
		return r, err
	}
	return config.ToRetention(), nil
}

// enforceRetentionForDeletion checks if it is appropriate to remove an
// object according to locking configuration when this is lifecycle/ bucket quota asking.
func enforceRetentionForDeletion(ctx context.Context, objInfo ObjectInfo) (locked bool) {
	if objInfo.DeleteMarker {
		return false
	}

	lhold := objectlock.GetObjectLegalHoldMeta(objInfo.UserDefined)
	if lhold.Status.Valid() && lhold.Status == objectlock.LegalHoldOn {
		return true
	}

	ret := objectlock.GetObjectRetentionMeta(objInfo.UserDefined)
	if ret.Mode.Valid() && (ret.Mode == objectlock.RetCompliance || ret.Mode == objectlock.RetGovernance) {
		t, err := objectlock.UTCNowNTP()
		if err != nil {
			internalLogIf(ctx, err, logger.WarningKind)
			return true
		}
		if ret.RetainUntilDate.After(t) {
			return true
		}
	}
	return false
}

// enforceRetentionBypassForDelete enforces whether an existing object under governance can be deleted
// with governance bypass headers set in the request.
// Objects under site wide WORM can never be overwritten.
// For objects in "Governance" mode, overwrite is allowed if a) object retention date is past OR
// governance bypass headers are set and user has governance bypass permissions.
// Objects in "Compliance" mode can be overwritten only if retention date is past.
func enforceRetentionBypassForDelete(ctx context.Context, r *http.Request, bucket string, object ObjectToDelete, oi ObjectInfo, gerr error) error {
	if gerr != nil { // error from GetObjectInfo
		if _, ok := gerr.(MethodNotAllowed); ok {
			// This happens usually for a delete marker
			if oi.DeleteMarker || !oi.VersionPurgeStatus.Empty() {
				// Delete marker should be present and valid.
				return nil
			}
		}
		if isErrObjectNotFound(gerr) || isErrVersionNotFound(gerr) {
			return nil
		}
		return gerr
	}

	lhold := objectlock.GetObjectLegalHoldMeta(oi.UserDefined)
	if lhold.Status.Valid() && lhold.Status == objectlock.LegalHoldOn {
		return ObjectLocked{}
	}

	ret := objectlock.GetObjectRetentionMeta(oi.UserDefined)
	if ret.Mode.Valid() {
		switch ret.Mode {
		case objectlock.RetCompliance:
			// In compliance mode, a protected object version can't be overwritten
			// or deleted by any user, including the root user in your AWS account.
			// When an object is locked in compliance mode, its retention mode can't
			// be changed, and its retention period can't be shortened. Compliance mode
			// ensures that an object version can't be overwritten or deleted for the
			// duration of the retention period.
			t, err := objectlock.UTCNowNTP()
			if err != nil {
				internalLogIf(ctx, err, logger.WarningKind)
				return ObjectLocked{}
			}

			if !ret.RetainUntilDate.Before(t) {
				return ObjectLocked{}
			}
			return nil
		case objectlock.RetGovernance:
			// In governance mode, users can't overwrite or delete an object
			// version or alter its lock settings unless they have special
			// permissions. With governance mode, you protect objects against
			// being deleted by most users, but you can still grant some users
			// permission to alter the retention settings or delete the object
			// if necessary. You can also use governance mode to test retention-period
			// settings before creating a compliance-mode retention period.
			// To override or remove governance-mode retention settings, a
			// user must have the s3:BypassGovernanceRetention permission
			// and must explicitly include x-amz-bypass-governance-retention:true
			// as a request header with any request that requires overriding
			// governance mode.
			//
			byPassSet := objectlock.IsObjectLockGovernanceBypassSet(r.Header)
			if !byPassSet {
				t, err := objectlock.UTCNowNTP()
				if err != nil {
					internalLogIf(ctx, err, logger.WarningKind)
					return ObjectLocked{}
				}

				if !ret.RetainUntilDate.Before(t) {
					return ObjectLocked{}
				}
				return nil
			}
			// https://docs.aws.amazon.com/AmazonS3/latest/dev/object-lock-overview.html#object-lock-retention-modes
			// If you try to delete objects protected by governance mode and have s3:BypassGovernanceRetention, the operation will succeed.
			if checkRequestAuthType(ctx, r, policy.BypassGovernanceRetentionAction, bucket, object.ObjectName) != ErrNone {
				return errAuthentication
			}
		}
	}
	return nil
}

// enforceRetentionBypassForPut enforces whether an existing object under governance can be overwritten
// with governance bypass headers set in the request.
// Objects under site wide WORM cannot be overwritten.
// For objects in "Governance" mode, overwrite is allowed if a) object retention date is past OR
// governance bypass headers are set and user has governance bypass permissions.
// Objects in compliance mode can be overwritten only if retention date is being extended. No mode change is permitted.
func enforceRetentionBypassForPut(ctx context.Context, r *http.Request, oi ObjectInfo, objRetention *objectlock.ObjectRetention, cred auth.Credentials, owner bool) error {
	byPassSet := objectlock.IsObjectLockGovernanceBypassSet(r.Header)

	t, err := objectlock.UTCNowNTP()
	if err != nil {
		internalLogIf(ctx, err, logger.WarningKind)
		return ObjectLocked{Bucket: oi.Bucket, Object: oi.Name, VersionID: oi.VersionID}
	}

	// Pass in relative days from current time, to additionally
	// to verify "object-lock-remaining-retention-days" policy if any.
	days := int(math.Ceil(math.Abs(objRetention.RetainUntilDate.Sub(t).Hours()) / 24))

	ret := objectlock.GetObjectRetentionMeta(oi.UserDefined)
	if ret.Mode.Valid() {
		// Retention has expired you may change whatever you like.
		if ret.RetainUntilDate.Before(t) {
			apiErr := isPutRetentionAllowed(oi.Bucket, oi.Name,
				days, objRetention.RetainUntilDate.Time,
				objRetention.Mode, false, r, cred,
				owner)
			if apiErr == ErrAccessDenied {
				return errAuthentication
			}
			return nil
		}

		switch ret.Mode {
		case objectlock.RetGovernance:
			// Removing the retention, changing its mode or shortening it
			// releases the active one: that needs the bypass header and
			// s3:BypassGovernanceRetention (fork note 134).
			releases := objRetention.Mode != objectlock.RetGovernance || objRetention.RetainUntilDate.Before(ret.RetainUntilDate.Time)
			if releases && !byPassSet {
				return ObjectLocked{Bucket: oi.Bucket, Object: oi.Name, VersionID: oi.VersionID}
			}
			govPerm := isPutRetentionAllowed(oi.Bucket, oi.Name, days,
				objRetention.RetainUntilDate.Time, objRetention.Mode,
				releases, r, cred, owner)
			if govPerm == ErrAccessDenied {
				return errAuthentication
			}
			return nil
		case objectlock.RetCompliance:
			// Compliance retention mode cannot be changed or shortened.
			// https://docs.aws.amazon.com/AmazonS3/latest/dev/object-lock-overview.html#object-lock-retention-modes
			if objRetention.Mode != objectlock.RetCompliance || objRetention.RetainUntilDate.Before(ret.RetainUntilDate.Time) {
				return ObjectLocked{Bucket: oi.Bucket, Object: oi.Name, VersionID: oi.VersionID}
			}
			apiErr := isPutRetentionAllowed(oi.Bucket, oi.Name,
				days, objRetention.RetainUntilDate.Time, objRetention.Mode,
				false, r, cred, owner)
			if apiErr == ErrAccessDenied {
				return errAuthentication
			}
			return nil
		}
		return nil
	} // No pre-existing retention metadata present.

	apiErr := isPutRetentionAllowed(oi.Bucket, oi.Name,
		days, objRetention.RetainUntilDate.Time,
		objRetention.Mode, false, r, cred, owner)
	if apiErr == ErrAccessDenied {
		return errAuthentication
	}
	return nil
}

// lockReadErr decides a write by the error of reading the version it
// replaces: no such version, or a delete marker, holds no lock; any other
// error leaves the lock unknown and refuses the write (fork note 217).
func lockReadErr(ctx context.Context, oi ObjectInfo, err error) APIErrorCode {
	if err == nil || isErrObjectNotFound(err) || isErrVersionNotFound(err) {
		return ErrNone
	}
	if _, ok := err.(MethodNotAllowed); ok && oi.DeleteMarker {
		return ErrNone
	}
	return toAPIErrorCode(ctx, err)
}

// checkPutObjectLockAllowed enforces object retention policy and legal hold policy
// for requests with WORM headers
// See https://docs.aws.amazon.com/AmazonS3/latest/dev/object-lock-managing.html for the spec.
// For non-existing objects with object retention headers set, this method returns ErrNone if bucket has
// locking enabled and user has requisite permissions (s3:PutObjectRetention)
// If object exists on object store and site wide WORM enabled - this method
// returns an error. For objects in "Governance" mode, overwrite is allowed if the retention date has expired.
// For objects in "Compliance" mode, retention date cannot be shortened, and mode cannot be altered.
// For objects with legal hold header set, the s3:PutObjectLegalHold permission is expected to be set
// Both legal hold and retention can be applied independently on an object
// versionID is the version the write replaces in place, if any; a GOVERNANCE
// lock on it needs the bypass header and bypassPermErr ErrNone (note 181).
// A write marked as a replica is decided by replicaOverLock instead, and
// keeps the lock of that version where it sets none; sameData says the
// write is a copy of that version onto itself (fork note 191).
func checkPutObjectLockAllowed(ctx context.Context, rq *http.Request, bucket, object, versionID string, sameData bool, getObjectInfoFn GetObjectInfoFn, retentionPermErr, legalHoldPermErr, bypassPermErr APIErrorCode) (objectlock.RetMode, objectlock.RetentionDate, objectlock.ObjectLegalHold, APIErrorCode) {
	var mode objectlock.RetMode
	var retainDate objectlock.RetentionDate
	var legalHold objectlock.ObjectLegalHold

	retentionRequested := objectlock.IsObjectLockRetentionRequested(rq.Header)
	legalHoldRequested := objectlock.IsObjectLockLegalHoldRequested(rq.Header)

	retentionCfg, err := globalBucketObjectLockSys.Get(bucket)
	if err != nil {
		return mode, retainDate, legalHold, ErrInvalidBucketObjectLockConfiguration
	}

	if !retentionCfg.LockEnabled {
		if legalHoldRequested || retentionRequested {
			return mode, retainDate, legalHold, ErrInvalidBucketObjectLockConfiguration
		}

		// If this not a WORM enabled bucket, we should return right here.
		return mode, retainDate, legalHold, ErrNone
	}

	replica := rq.Header.Get(xhttp.AmzBucketReplicationStatus) == replication.Replica.String()

	// checkDirObjectLock decides for the null version of a key ending in "/".
	dirNull := isDirObject(object) && versionID == nullVersionID
	if versionID != "" && replica {
		objInfo, err := getObjectInfoFn(ctx, bucket, object, ObjectOptions{VersionID: versionID})
		if code := lockReadErr(ctx, objInfo, err); code != ErrNone {
			return mode, retainDate, legalHold, code
		}
		if err == nil {
			if !dirNull {
				if code := replicaOverLock(ctx, rq, objInfo, sameData); code != ErrNone {
					return mode, retainDate, legalHold, code
				}
			}
			// What the replica does not set, the version keeps.
			r := objectlock.GetObjectRetentionMeta(objInfo.UserDefined)
			mode, retainDate = r.Mode, r.RetainUntilDate
			legalHold = objectlock.GetObjectLegalHoldMeta(objInfo.UserDefined)
		}
	}
	if versionID != "" && !replica && !dirNull {
		objInfo, err := getObjectInfoFn(ctx, bucket, object, ObjectOptions{VersionID: versionID})
		if code := lockReadErr(ctx, objInfo, err); code != ErrNone {
			return mode, retainDate, legalHold, code
		}
		if err == nil {
			r := objectlock.GetObjectRetentionMeta(objInfo.UserDefined)
			t, err := objectlock.UTCNowNTP()
			if err != nil {
				internalLogIf(ctx, err, logger.WarningKind)
				return mode, retainDate, legalHold, ErrObjectLocked
			}
			if r.Mode == objectlock.RetCompliance && r.RetainUntilDate.After(t) {
				return mode, retainDate, legalHold, ErrObjectLocked
			}
			// As for a delete.
			if r.Mode == objectlock.RetGovernance && r.RetainUntilDate.After(t) {
				if !objectlock.IsObjectLockGovernanceBypassSet(rq.Header) {
					return mode, retainDate, legalHold, ErrObjectLocked
				}
				if bypassPermErr != ErrNone {
					return mode, retainDate, legalHold, bypassPermErr
				}
			}
			mode = r.Mode
			retainDate = r.RetainUntilDate
			legalHold = objectlock.GetObjectLegalHoldMeta(objInfo.UserDefined)
			// Disallow overwriting an object on legal hold
			if legalHold.Status == objectlock.LegalHoldOn {
				return mode, retainDate, legalHold, ErrObjectLocked
			}
		}
	}

	if legalHoldRequested {
		var lerr error
		if legalHold, lerr = objectlock.ParseObjectLockLegalHoldHeaders(rq.Header); lerr != nil {
			return mode, retainDate, legalHold, toAPIErrorCode(ctx, lerr)
		}
		if legalHoldPermErr != ErrNone {
			return mode, retainDate, legalHold, legalHoldPermErr
		}
	}

	if retentionRequested {
		lh, err := objectlock.ParseObjectLockLegalHoldHeaders(rq.Header)
		if err != nil {
			return mode, retainDate, lh, toAPIErrorCode(ctx, err)
		}
		if legalHoldRequested || !replica {
			legalHold = lh
		}
		rMode, rDate, err := objectlock.ParseObjectLockRetentionHeaders(rq.Header)
		if err != nil && (!replica || rMode != "" || !rDate.IsZero()) {
			return mode, retainDate, legalHold, toAPIErrorCode(ctx, err)
		}
		if retentionPermErr != ErrNone {
			return mode, retainDate, legalHold, retentionPermErr
		}
		return rMode, rDate, legalHold, ErrNone
	}
	if replica { // replica inherits retention metadata only from source, or keeps the version's
		return mode, retainDate, legalHold, ErrNone
	}
	if !retentionRequested && retentionCfg.Validity > 0 {
		if retentionPermErr != ErrNone {
			return mode, retainDate, legalHold, retentionPermErr
		}

		t, err := objectlock.UTCNowNTP()
		if err != nil {
			internalLogIf(ctx, err, logger.WarningKind)
			return mode, retainDate, legalHold, ErrObjectLocked
		}

		if !legalHoldRequested && retentionCfg.LockEnabled {
			// inherit retention from bucket configuration
			return retentionCfg.Mode, objectlock.RetentionDate{Time: t.Add(retentionCfg.Validity)}, legalHold, ErrNone
		}
		return "", objectlock.RetentionDate{}, legalHold, ErrNone
	}
	return mode, retainDate, legalHold, ErrNone
}

// replicaOverLock decides a write marked as a replica that names an existing
// version. Under active COMPLIANCE retention or legal hold the version keeps
// its data: only a copy of the version onto itself (sameData) is written,
// and COMPLIANCE is neither changed to another mode nor shortened. Releasing
// a legal hold needs s3:PutObjectLegalHold, as checked by the caller.
// GOVERNANCE is left to the source, which checked the bypass when its user
// released it: a replica does not carry the bypass (fork note 191).
func replicaOverLock(ctx context.Context, rq *http.Request, oi ObjectInfo, sameData bool) APIErrorCode {
	locked, ret, err := replicaLock(oi)
	if err != nil {
		internalLogIf(ctx, err, logger.WarningKind)
		return ErrObjectLocked
	}
	if !locked {
		return ErrNone
	}
	if !sameData {
		return ErrObjectLocked
	}
	if ret.Mode == objectlock.RetCompliance && objectlock.IsObjectLockRetentionRequested(rq.Header) {
		rMode, rDate, err := objectlock.ParseObjectLockRetentionHeaders(rq.Header)
		if err != nil || rMode != objectlock.RetCompliance || rDate.Before(ret.RetainUntilDate.Time) {
			return ErrObjectLocked
		}
	}
	return ErrNone
}

// replicaLock says whether a version is locked against a replica: legal hold
// on, or COMPLIANCE retention not yet expired. ret is its retention.
func replicaLock(oi ObjectInfo) (locked bool, ret objectlock.ObjectRetention, err error) {
	ret = objectlock.GetObjectRetentionMeta(oi.UserDefined)
	if objectlock.GetObjectLegalHoldMeta(oi.UserDefined).Status == objectlock.LegalHoldOn {
		return true, ret, nil
	}
	if ret.Mode != objectlock.RetCompliance {
		return false, ret, nil
	}
	t, err := objectlock.UTCNowNTP()
	if err != nil {
		return true, ret, err
	}
	return !ret.RetainUntilDate.Before(t), ret, nil
}

// enforceReplicaLockForDelete decides a delete marked as a replica that names
// a version: a version locked by replicaLock stays. A version that is not on
// disk (the delete marker a replica creates) is not refused (fork note 191).
func enforceReplicaLockForDelete(ctx context.Context, oi ObjectInfo, gerr error) error {
	if gerr != nil {
		if _, ok := gerr.(MethodNotAllowed); ok && (oi.DeleteMarker || !oi.VersionPurgeStatus.Empty()) {
			return nil
		}
		if isErrObjectNotFound(gerr) || isErrVersionNotFound(gerr) {
			return nil
		}
		return gerr
	}
	locked, _, err := replicaLock(oi)
	if err != nil {
		internalLogIf(ctx, err, logger.WarningKind)
	}
	if locked {
		return ObjectLocked{Bucket: oi.Bucket, Object: oi.Name, VersionID: oi.VersionID}
	}
	return nil
}

// keepObjectLockMetadata copies into metadata the retention and the legal
// hold of stored where metadata sets none (fork note 191).
func keepObjectLockMetadata(metadata, stored map[string]string) {
	if !objectlock.GetObjectRetentionMeta(metadata).Mode.Valid() {
		if ret := objectlock.GetObjectRetentionMeta(stored); ret.Mode.Valid() {
			metadata[strings.ToLower(xhttp.AmzObjectLockMode)] = string(ret.Mode)
			metadata[strings.ToLower(xhttp.AmzObjectLockRetainUntilDate)] = amztime.ISO8601Format(ret.RetainUntilDate.UTC())
		}
	}
	if !objectlock.GetObjectLegalHoldMeta(metadata).Status.Valid() {
		if hold := objectlock.GetObjectLegalHoldMeta(stored); hold.Status.Valid() {
			metadata[strings.ToLower(xhttp.AmzObjectLockLegalHold)] = string(hold.Status)
		}
	}
}

// checkDirObjectLock refuses a write that would replace in place the locked
// null version of a key ending in "/". An empty object (size 0, -1 is unknown)
// may replace an empty one not on legal hold when ret is not weaker (note 180).
// A write marked as a replica is refused only by a lock replicaLock sees
// (fork note 191).
func checkDirObjectLock(ctx context.Context, bucket, object string, opts ObjectOptions, size int64, ret objectlock.ObjectRetention, replica bool, getObjectInfoFn GetObjectInfoFn) error {
	if !isDirObject(object) || opts.VersionID != nullVersionID {
		return nil
	}
	cfg, err := globalBucketObjectLockSys.Get(bucket)
	if err != nil {
		return err
	}
	if !cfg.LockEnabled {
		return nil
	}
	oi, err := getObjectInfoFn(ctx, bucket, object, ObjectOptions{VersionID: nullVersionID})
	if err != nil {
		if isErrObjectNotFound(err) || isErrVersionNotFound(err) {
			return nil
		}
		return err
	}
	if !enforceRetentionForDeletion(ctx, oi) {
		return nil
	}
	if replica {
		if locked, _, _ := replicaLock(oi); !locked {
			return nil
		}
	}
	old := objectlock.GetObjectRetentionMeta(oi.UserDefined)
	keeps := (ret.Mode == old.Mode || ret.Mode == objectlock.RetCompliance) && !ret.RetainUntilDate.Before(old.RetainUntilDate.Time)
	actualSize, err := oi.GetActualSize()
	if size == 0 && err == nil && actualSize == 0 && keeps && objectlock.GetObjectLegalHoldMeta(oi.UserDefined).Status != objectlock.LegalHoldOn {
		return nil
	}
	return ObjectLocked{Bucket: bucket, Object: object, VersionID: nullVersionID}
}

// postPolicyDefaultRetention returns the object-lock metadata that a
// PostPolicy upload gets from its bucket's default retention, or none when
// the bucket has no default retention. Like a PUT without retention
// headers, it needs no s3:PutObjectRetention: isPutActionAllowed does not
// check that permission when the request asks for no retention of its own.
func postPolicyDefaultRetention(ctx context.Context, bucket string) (map[string]string, APIErrorCode) {
	retentionCfg, err := globalBucketObjectLockSys.Get(bucket)
	if err != nil {
		return nil, ErrInvalidBucketObjectLockConfiguration
	}
	if !retentionCfg.LockEnabled || retentionCfg.Validity <= 0 {
		return nil, ErrNone
	}
	t, err := objectlock.UTCNowNTP()
	if err != nil {
		internalLogIf(ctx, err, logger.WarningKind)
		return nil, ErrObjectLocked
	}
	return map[string]string{
		strings.ToLower(xhttp.AmzObjectLockMode):            string(retentionCfg.Mode),
		strings.ToLower(xhttp.AmzObjectLockRetainUntilDate): amztime.ISO8601Format(t.Add(retentionCfg.Validity).UTC()),
	}, ErrNone
}

// NewBucketObjectLockSys returns initialized BucketObjectLockSys
func NewBucketObjectLockSys() *BucketObjectLockSys {
	return &BucketObjectLockSys{}
}
