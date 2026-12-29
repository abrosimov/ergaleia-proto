# ergaleia-proto

The schemas of [ergaleia](https://github.com/abrosimov/ergaleia), and the Go module and Python
package generated from them.

| Path | Holds |
|---|---|
| `proto/ergaleia/transcript/` | The transcript contract (the Envelope) |
| `proto/ergaleia/third_party/<vendor>/` | The vendors' log formats; one directory per schema revision, never edited once released |
| `proto/ergaleia/schemacatalogue/`, `catalogue/catalogue.txtpb` | The catalogue mapping each vendor version to the schema revision that decodes its logs; every revision directory has an entry |
| `proto/ergaleia/agenttools/`, `proto/ergaleia/logformat/` | Agent tool and log record messages |
| `tools/schemacheck/` | The checks CI runs on the schemas and the catalogue, and the release's version computation and Go module assembly |
| `release/_go/` | Hand-written Go sources the release adds to the generated module; the go command skips a directory whose name starts with `_`, so the copy left in the tagged tree builds nothing |
| `python/` | The Python package definition; its code is generated at release time |
| `VERSION_MAJOR` | The major version of the next release |

`master` holds sources only: generated code is never committed there. `task --list` shows the
checks CI runs; `task check` and `task dry-run` run them locally.

## Releases

Every merge to `master` that changes the schemas or the catalogue is released by
`.github/workflows/release.yml`. The version is computed, never typed, from the change since the
last tag `vX.Y.Z`:

- a new vendor schema revision, catalogue entry, field or package is a minor release;
- a change to comments only is a patch release;
- a change to how the code is generated (the `buf.gen.*.yaml` templates, `release/_go`,
  `python/`, `tools/schemacheck`) is not released on its own and ships with the next schema or
  catalogue change;
- a removal is a major release, and is accepted only when the pull request raises `VERSION_MAJOR`
  above the last tag's major version. Without that, `buf breaking` against the last tag must pass.
  With it, `buf breaking` still runs with only its deletion rules lifted, so renumbering a field or
  changing its type fails in a major release too. Released vendor schema revisions stay as they
  are either way.

A release adds the generated Go module to the released commit in a commit outside `master`, whose
only ref is the tag, and publishes the generated Python package `ergaleia-proto` with the same
version to PyPI by trusted publishing. CI on every pull request builds both, up to but not
including the tag push and the upload.

A release that stopped part-way is retried by running the release workflow by hand on `master`:
without input it releases `master`'s head again, publishing only to PyPI when its tag is already
out; with `tag` set to `vX.Y.Z` it builds that release's Python package from the commit the tag
released and publishes it, whatever `master` holds now.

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
