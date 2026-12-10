# Go conventions and checks

## Daily checks

Run checks from the module root:

```sh
go test -race ./internal/...  # fast package-scoped loop while iterating
go run ./tools/check          # gofmt, go vet ./..., golangci-lint run, go test -race ./...
go run ./tools/check fmt      # format all Go files in place
go run ./tools/check vuln     # govulncheck ./... (on demand or before releases)
```

`tools/check` launches pinned `golangci-lint` and `govulncheck` via `go run module@version`. Set `GOLANGCI_LINT_BIN` or `GOVULNCHECK_BIN` to point at preinstalled binaries in offline or sandboxed environments.

Optional `.githooks/pre-commit` runs `gofmt` and `go vet ./...` locally so commits finish in under a second without downloading tools.

## Linting

`.golangci.yml` is the single source of truth for enabled linters and scoped exclusions (production paths stay strict while `_test.go` relaxes selected rules). Any `//nolint` directive must name the specific linter and explain why.

## Go conventions

- **Errors**: Handle returned errors. Wrap with `%w` when adding caller-relevant context. Check errors with `errors.Is` and `errors.As`. Keep error strings lowercase without trailing punctuation, and avoid `panic` for ordinary errors.
- **Context & concurrency**: Pass `context.Context` as the first parameter (after `*testing.T` in tests); avoid storing contexts in structs. Every goroutine should have a clear owner and exit condition.
- **Packages & APIs**: Use short, lowercase, singular package names (avoid `util` or `common`). Keep exported APIs small and documented; `internal/` code does not need boilerplate doc comments on every symbol.
- **Types & interfaces**: Define small interfaces at the consumer and return concrete types when practical. Avoid `init` functions and mutable package-level state. Prefer `time.Duration` over unit-suffixed integers, and copy slices or maps at boundaries if callers may mutate them.
- **Tests**: Prefer table-driven tests when cases share a shape, and call `t.Helper()` in test helpers.
