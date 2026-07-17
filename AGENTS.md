# AGENTS.md

## Local Go Commands

- Default verification uses the published `fba-go` version:
  - `make test`
  - `make run`
- When changing `fba-go` and `fba-go-admin` together, create ignored
  `go.local.mod` from `go.mod`, add
  `replace github.com/yuWorm/fba-go => ../fba-go`, then run
  `go mod tidy -modfile=go.local.mod`.
- Use `make L=1 test`, `make L=1 run`, or direct Go commands with
  `-modfile=go.local.mod` only after that local modfile exists.
- Keep `GOWORK=off` for release-module verification.
