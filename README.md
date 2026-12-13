# Dimora

Dimora is a household portal for plants, inventory, chores, personal records and the Cassetto phone vault.

The Kubernetes Ingress serves `http://dimora.pi` and `http://home-keep.pi`. Both
origins can use the API with their own host-scoped session. Argo CD places the `home-keep` workload and Service in the `dimora` namespace.

Run `go test -count=1 ./...` to test the Go service. See the
[architecture guide](docs/ARCHITECTURE.md) for configuration and local builds.
Argo CD reads the workload manifests from `k8s/`. The sanitized
`k8s/secret.example.yaml` describes the Secret supplied by `pi-cluster-vault`.
