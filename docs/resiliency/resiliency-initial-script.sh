#!/usr/bin/env bash
# This script will run inside ubuntu-pod that is located at default namespace in the cluster
# This script will not and should not be executed in the self hosted runner

echo "script failed" >resiliency-initial.log # assume initial state

echo "sleep to wait for MinIO Server to be ready prior mc commands"
# https://github.com/minio/mc/issues/3599

MINIO_SERVER_URL="http://127.0.0.1:9000"
ALIAS_NAME=myminio
BUCKET="test-bucket"
SRC_DIR="/tmp/data"
INLINED_DIR="/tmp/inlined"
DEST_DIR="/tmp/dest"

# nginx in front of the cluster keeps its default max_fails=1 and
# fail_timeout=10s. If its first request arrives before the nodes listen, it
# marks all four upstreams down and answers 502 for 10 seconds, which used to
# be this whole window. 60 attempts outlast that with margin.
TIMEOUT=60
while true; do
	if [[ ${TIMEOUT} -le 0 ]]; then
		echo retry: timeout while running: mc alias set
		exit 1
	fi
	eval ./mc alias set "${ALIAS_NAME}" "${MINIO_SERVER_URL}" minioadmin minioadmin && break
	TIMEOUT=$((TIMEOUT - 1))
	sleep 1
done

./mc ready "${ALIAS_NAME}"

./mc mb "${ALIAS_NAME}"/"${BUCKET}"
rm -rf "${SRC_DIR}" "${INLINED_DIR}" "${DEST_DIR}" && mkdir -p "${SRC_DIR}" "${INLINED_DIR}" "${DEST_DIR}"
for idx in {1..10}; do
	# generate random nr of blocks
	COUNT=$((RANDOM % 100 + 100))
	# generate random content
	dd if=/dev/urandom bs=50K count="${COUNT}" of="${SRC_DIR}"/file"$idx"
done

# create small object that will be inlined into xl.meta
dd if=/dev/urandom bs=50K count=1 of="${INLINED_DIR}"/inlined

upload() {
	./mc cp --quiet --recursive "${SRC_DIR}/" "${ALIAS_NAME}"/"${BUCKET}"/initial-data/ &&
		./mc cp --quiet --recursive "${INLINED_DIR}/" "${ALIAS_NAME}"/"${BUCKET}"/inlined-data/
}

# The healing tests remove or damage a known number of an object's copies and
# expect the colour that leaves at the default parity: they assume each
# object has a copy on all 16 drives of its erasure set (/data1-4 or
# /data5-8 of every node) and the set's default parity. mc ready does not
# promise that. A node that set up its drives before a peer had brought its
# own up keeps that peer's drive slots empty until its next reconnect (up to
# 15 s); an upload served by that node in the meantime gets its parity raised
# by one per missing drive (storage class AvailabilityOptimized) and no copy
# there. mc admin info cannot show it: each node reports its own drives
# only. So check the objects themselves and, while any is not in place,
# upload again: once every node sees every drive, the new upload is.
readonly PARITY_RAISED_KEY=x-minio-internal-erasure-upgraded
objects_not_in_place() {
	local node
	for node in 1 2 3 4; do
		# The node image has sh and cat, no grep: print every xl.meta of the
		# bucket behind a marker line and match on this side.
		docker exec "resiliency-minio${node}-1" /bin/sh -c '
			for f in /data*/'"${BUCKET}"'/*/*/xl.meta; do
				[ -f "$f" ] || continue
				printf "\n@@XLMETA %s @@\n" "$f"
				cat "$f"
			done'
	done | grep -a -o -E "@@XLMETA [^ ]+ @@|${PARITY_RAISED_KEY}" | awk '
		$1 == "@@XLMETA" {
			split($2, p, "/") # "", "dataN", bucket, dir, object, "xl.meta"
			obj = p[4] "/" p[5]
			drive = substr(p[2], 5) + 0
			copies[obj]++
			in_set[obj, drive <= 4 ? 1 : 2]++
			next
		}
		{ raised[obj] = 1 }
		END {
			for (i = 1; i <= 10; i++) want["initial-data/file" i] = 1
			want["inlined-data/inlined"] = 1
			for (obj in want)
				if (copies[obj] != 16 || (in_set[obj, 1] != 16 && in_set[obj, 2] != 16) || raised[obj])
					printf "%s(copies=%d%s)\n", obj, copies[obj], raised[obj] ? ",parity-raised" : ""
		}'
}

upload || exit 1
TIMEOUT=60
while true; do
	NOT_IN_PLACE=$(objects_not_in_place)
	[[ -z ${NOT_IN_PLACE} ]] && break
	if [[ ${TIMEOUT} -le 0 ]]; then
		echo "objects not on every drive of their set at the default parity: ${NOT_IN_PLACE//$'\n'/ }"
		exit 1
	fi
	echo "not in place yet, uploading again: ${NOT_IN_PLACE//$'\n'/ }"
	sleep 5
	TIMEOUT=$((TIMEOUT - 5))
	upload || exit 1
done
echo "script passed" >resiliency-initial.log
