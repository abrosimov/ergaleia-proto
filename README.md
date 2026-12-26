# ergaleia-proto

The schemas of [ergaleia](https://github.com/abrosimov/ergaleia), and the Go module and Python
package generated from them.

| Path | Holds |
|---|---|
| `proto/ergaleia/transcript/` | The transcript contract (the Envelope) |
| `proto/ergaleia/third_party/<vendor>/` | The vendors' log formats; one directory per released Antigravity schema revision, never edited once released |
| `proto/ergaleia/schemacatalogue/`, `catalogue/catalogue.txtpb` | The catalogue mapping each vendor version to the schema revision that decodes its logs |
| `proto/ergaleia/agenttools/`, `proto/ergaleia/logformat/` | Agent tool and log record messages |
| `tools/schemacheck/` | The checks CI runs on the schemas and the catalogue, and the release's version computation and Go module assembly |
| `release/go/` | Hand-written Go sources the release adds to the generated module |
| `python/` | The Python package definition; its code is generated at release time |
| `VERSION_MAJOR` | The major version of the next release |

`master` holds sources only: generated code is never committed there. `task --list` shows the
checks CI runs; `task check` and `task dry-run` run them locally.

## Releases

Every merge to `master` that changes the schemas or the catalogue is released by
`.github/workflows/release.yml`. The version is computed, never typed, from the change since the
last tag `vX.Y.Z`:

- a new vendor schema revision, catalogue entry, field or package is a minor release;
- a change to comments or generation only is a patch release;
- a removal is a major release, and is accepted only when the pull request raises `VERSION_MAJOR`
  above the last tag's major version. Without that, `buf breaking` against the last tag must pass,
  and released vendor schema revisions must stay as they are.

A release adds the generated Go module to the released commit in a commit outside `master`, whose
only ref is the tag, and publishes the generated Python package `ergaleia-proto` with the same
version to PyPI by trusted publishing. CI on every pull request builds both, up to but not
including the tag push and the upload.

## Using it

Go:

```sh
go get github.com/abrosimov/ergaleia-proto@vX.Y.Z
```

From `v2.0.0` on, the module path carries the major version: `github.com/abrosimov/ergaleia-proto/v2`.

Python:

```sh
pip install ergaleia-proto==X.Y.Z
```

The catalogue ships in the package as `ergaleia/schemacatalogue/v1/catalogue.txtpb`.
