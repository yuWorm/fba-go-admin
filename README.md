# fba-go-admin

`fba-go-admin` is the official versioned Admin backend for
[`fba-go`](https://github.com/yuWorm/fba-go). It owns the Admin runtime,
built-in business modules, and reusable integrations. Project scaffolding is
embedded in the `fbago` CLI and is not maintained in this repository.

## Public Surface

- `admin.Run` and `admin.Options`: application bootstrap.
- `modules/<id>.FBAPlugin`: stable plugin facades for generated projects.
- `plugins.yaml`: module registration source of truth.
- `internal/generated/fba_plugins.gen.go`: deterministic generated registration.
- `plugins.lock`: resolved module metadata.

Generated projects depend on this module without copying its implementation:

```bash
go get github.com/yuWorm/fba-go-admin@v0.1.0
fbago plugin sync
```

## Development

Use the published `fba-go` dependency:

```bash
make tidy
make test
make run
```

To test against a sibling `fba-go` checkout without changing the release
module file:

```bash
cp go.mod go.local.mod
go mod edit -modfile=go.local.mod \
  -replace github.com/yuWorm/fba-go=../fba-go
go mod tidy -modfile=go.local.mod
make L=1 test
```

Refresh and verify plugin registration with:

```bash
make generate
make check-generated
```

Release tags use ordinary root-module semantic versions such as `v0.1.0`.
