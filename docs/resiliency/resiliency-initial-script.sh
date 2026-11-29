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

# mc ready waits for read quorum only. An upload made while a node still does
# not see some drives makes PutObject raise the object's parity
# (AvailabilityOptimized) and write no copy to those drives, so the healing
# tests start from a state they do not expect. Wait until every drive is
# online and every node reaches every peer, eight answers in a row: nginx
# round-robins over the four nodes, so each of them answers twice.
all_drives_online() {
	./mc admin info "${ALIAS_NAME}" --json | jq -e '
		.info.backend as $b
		| ([$b.totalSets, $b.totalDrivesPerSet] | transpose | map(.[0] * .[1]) | add) as $total
		| $b.offlineDisks == 0 and $b.onlineDisks == $total
		  and all(.info.servers[]; .state == "online" and all((.network // {})[]; . == "online"))
	' >/dev/null 2>&1
}
TIMEOUT=120
IN_A_ROW=0
while [[ ${IN_A_ROW} -lt 8 ]]; do
	if [[ ${TIMEOUT} -le 0 ]]; then
		echo "retry: timeout while waiting for every drive and peer to be online"
		./mc admin info "${ALIAS_NAME}"
		exit 1
	fi
	if all_drives_online; then
		IN_A_ROW=$((IN_A_ROW + 1))
	else
		IN_A_ROW=0
		TIMEOUT=$((TIMEOUT - 1))
		sleep 1
	fi
done
echo "all drives and peers online"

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

if ./mc cp --quiet --recursive "${SRC_DIR}/" "${ALIAS_NAME}"/"${BUCKET}"/initial-data/; then
	if ./mc cp --quiet --recursive "${INLINED_DIR}/" "${ALIAS_NAME}"/"${BUCKET}"/inlined-data/; then
		echo "script passed" >resiliency-initial.log
	fi
fi
