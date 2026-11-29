# Contributing

## Change and check

Use [Nix](https://nixos.org/download/) with flakes enabled. If you are working on
an existing issue, comment with your approach first. See the
[security policy](SECURITY.md) for private reporting and security checks.

```sh
git switch main
git pull --ff-only
git switch -c fix/short-topic
nix develop
```

Make your changes, then run these checks in the development shell:

```sh
gofmt -w path/to/changed.go
go test -race ./...
go vet ./...
```

Run `go generate ./internal/database ./internal/testdb` when changing SQL queries
and include the generated changes. Write queries in `.sql` files and call the
sqlc-generated Go methods in application and test code. Use model APIs for
test setup when they express the intended state. Use synthetic data and reserved
addresses such as
`person@example.invalid` in tests. See the [test suite assessment](testing.md)
for guidance on which layer to test.

Use clear English names in code, lowercase English URL paths, and consistent
German terms in the UI. Follow [Effective Go](https://go.dev/doc/effective_go#names) and run
`go fmt ./...`. Keep comments short and reserve them for non-obvious constraints.
Use separate lines instead of semicolons to join shell commands.

## Commit and open a pull request

```sh
git diff
git add path/to/changed.go
git diff --cached
git commit -m 'fix(auth): validate account email'
git push -u origin HEAD
gh pr create --base main --title 'fix(auth): validate account email' --body ''
```

Use [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) for
commit subjects and PR titles: `<type>[(scope)][!]: <description>`.

- Use lowercase, imperative wording. Limit the description to 50 characters
  and omit sentence punctuation. Use lowercase alphanumeric scopes for code
  areas; omit the scope for cross-cutting changes.
- Mark incompatible changes with `!` before the colon.
- Use a title only, without issue or PR numbers. Leave PR and release
  descriptions empty. When squash merging, use the PR title verbatim without
  GitHub’s appended PR number.
