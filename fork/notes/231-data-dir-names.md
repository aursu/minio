# 231 — A data directory is a UUID in the server's own form; nested keys named like a UUID survive

Date: 2026-12-23. aursu.20 S32 (review 17b C2).

## What

`isDataDirName` (`cmd/metacache-walk.go`) takes a directory for an
object's data directory only when its name is a UUID in the canonical
form the server writes: 36 characters, lower case, `u.String() == name`.
Until now any name `uuid.Parse` accepts counted.

The three places that tell an object's data directories from the keys
nested under its name now use it:

- **`isDataDirName` itself.** The walk that decommission and rebalance
  run with `DescendObjects` (note 162), and `hasNestedObjects`, use it.
- **`xlStorage.deleteObjectKeepNested`** (`cmd/xl-storage.go`): the
  exact delete of decommission, rebalance, lifecycle "expire all
  versions" and batch expire. It used `uuid.Parse` directly.
- **`xlStorage.CleanAbandonedData`** (`cmd/xl-storage.go`), run by heal.
  It removes the UUID-named directories that `xl.meta` does not name, and
  used `uuid.Parse` directly.

## Why

Review 17b C2, verified on aursu.19. `uuid.Parse` also accepts these:

- 32 hex digits without dashes, for example an MD5;
- `urn:uuid:…`;
- `{…}`;
- upper case.

A key nested under an object's name, such as `a/0123…cdef` or
`a/urn:uuid:…`, was taken for a data directory of `a`:

- an exact delete of `a` moved it to the trash with `a`'s own entries;
- `CleanAbandonedData` of `a` deleted it as abandoned data, being in no
  version of `a`'s `xl.meta`.

Measured here on `master`: both lose all four forms, and a key under one
of them (`a/0123…cdef/leaf`). Note 162 named only the plain UUID as a
limit.

## Alternatives rejected

- **Tell a data directory by its contents** (part files only, no
  `xl.meta`, no subdirectory). That covers a key named exactly like a
  canonical UUID too, but it costs one more directory read per data
  directory. The decommission walk would pay it for every object, and
  the walk and the delete must classify the same way: if they disagree,
  a nested key is neither moved nor kept.
- **Read the data directories from `xl.meta`.** That is right for
  `CleanAbandonedData`, which already reads it, but abandoned
  directories, which `xl.meta` does not name, would then count as nested
  keys and never be cleaned. The delete and the walk would read
  `xl.meta` once more per object.

## Limits

- A nested key named exactly like a canonical, lower-case UUID is still
  taken for a data directory, as note 162 says. Such a key is a chance
  collision with the server's own names.
- Data directories written in another form never existed: the server
  names them with `mustGetUUID()`.

## Tests

`cmd/nested-data-dir-names_test.go`:

| Test | On `master`'s production files |
|---|---|
| `TestIsDataDirName`: a name from `mustGetUUID()` is a data directory; `plain-child`, 32 hex, `urn:uuid:…`, `{…}` and upper case are not | the four UUID-like names are taken for data directories |
| `TestNestedUUIDLikeKeysSurvive`: `b` and `a` each with those children and `0123…cdef/leaf`; `CleanAbandonedData` of `b` on every drive of its set; the exact delete of `a` | all five UUID-like children of each are gone |

- Mutations, each caught:
  - `isDataDirName` back to `uuid.Parse` alone;
  - the delete taking the four forms as data directories;
  - `CleanAbandonedData` taking a 32-character name as one.
- Lint, full `./cmd`.
