# Dimora

Dimora serves a multi-user portal with user and group grants, network access rules, and contextual Botany and Inventory telemetry. Cassetto and Vitals require authenticated access.

Build the client with `cd web && npm ci && npm run build`. Run `go vet ./...` and `go test -race ./...` from the repository root. Set `DATABASE_URL` to a disposable PostgreSQL database for integration tests.

See the [operator guide](docs/ARCHITECTURE.md) for account provisioning, network configuration, sensor adapters and deployment. Argo CD reads `k8s/`. Provision the Secret described in `k8s/secret.example.yaml` separately.
