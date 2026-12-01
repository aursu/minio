// List and download files inside a ZIP archive with the AWS SDK for
// JavaScript v3. The x-minio-extract header turns on MinIO's S3 ZIP
// extension (see ../../README.md).
const { S3Client, ListObjectsV2Command, GetObjectCommand } = require('@aws-sdk/client-s3');
const { createWriteStream } = require('node:fs');
const { pipeline } = require('node:stream/promises');

const s3 = new S3Client({
  endpoint: 'http://127.0.0.1:9000',
  region: 'us-east-1',
  forcePathStyle: true,
  credentials: {
    accessKeyId: 'YOUR-ACCESSKEYID',
    secretAccessKey: 'YOUR-SECRETACCESSKEY',
  },
});

// Send x-minio-extract: true with every request of this client. The
// "build" step runs before the request is signed.
s3.middlewareStack.add(
  (next) => async (args) => {
    args.request.headers['x-minio-extract'] = 'true';
    return next(args);
  },
  { step: 'build', name: 'minioExtractHeader' },
);

async function main() {
  // List all contents stored in the zip archive
  const list = await s3.send(new ListObjectsV2Command({
    Bucket: 'your-bucket',
    Prefix: 'path/to/file.zip/',
  }));
  console.log('Success', list.Contents);

  // Download a file in the archive and store it in /tmp/data.csv
  const object = await s3.send(new GetObjectCommand({
    Bucket: 'your-bucket',
    Key: 'path/to/file.zip/data.csv',
  }));
  await pipeline(object.Body, createWriteStream('/tmp/data.csv'));
}

main().catch((err) => {
  console.log('Error', err);
  process.exitCode = 1;
});
