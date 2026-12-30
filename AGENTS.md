# Working on AFS

V1 scope is frozen. Implementation is authorized. Do not deploy or publish without explicit approval.

Read [the v1 baseline](docs/design.md), [glossary](GLOSSARY.md), and [decisions](docs/adr/) before proposing changes. Ask before changing scope. Keep the README, code, comments, logs, errors and service help in English; keep design notes and ADRs in Chinese.

When changing the service:

- Prefer the smallest solution. Use one flat Go package, standard library only (including tests), concrete types, and local disk. No database or speculative adapters.
- Preserve five HTTP operations on two routes. Never serve HTML or log capability URLs, credentials, file names, contents or client IPs.
- Test observable behavior first with real temporary directories and HTTP handlers. Protect atomic claims, streaming, quota accounting and restart recovery.
- Before delivery, check gofmt, run `go vet ./...`, `go test ./...`, `go test -race ./...` and `go build -o afs .`. Report any checks not run.
