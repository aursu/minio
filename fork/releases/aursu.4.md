range reads of compressed and encrypted objects

aursu.3 plus:

- **Range reads of compressed and encrypted objects** failed at 1 MiB boundaries: the server answered 206 and sent no data, and clients saw "unexpected EOF". It happened when the compressed data before the range fitted into the first 64 KiB encryption package, as it does for highly compressible logs, CSV and text. Only reading was affected: objects already written read correctly after the update. Present upstream and in every earlier aursu release (#71).

**Changes you may notice:** range reads of compressed and encrypted objects no longer fail at 1 MiB boundaries.
