storage calls between nodes confined to the drive

aursu.2 plus:

- **Storage calls between nodes are confined to the drive** (#67). A holder of the internode token (every node, and anyone with the root credentials) could read, write, rename and delete files outside a drive through the storage calls that take paths from the request body, and reach the drive root with the volume `/`. Volumes and paths with `.` or `..` segments, and the drive root, are now refused. No advisory of its own; it follows CVE-2026-42600.

**Changes you may notice:** none.
