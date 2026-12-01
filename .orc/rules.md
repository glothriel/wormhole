# Rules for agents in glothriel/wormhole

- Go code lives in `pkg/` (api, apps, cmd, k8s, listeners, nginx, pairing,
  syncing, wg) and `main.go`; the Helm chart in `kubernetes/`; the
  end-to-end tests (Python with pytest, against a Kubernetes cluster) in
  `tests/`. The gate of every task is `go build ./...`, `go test ./...`
  and `golangci-lint run --new-from-merge-base=origin/master` (config
  `.golangci.yml`, the same as CI; findings in code you did not touch are
  not part of your task).
- Follow `.golangci.yml`: lines up to 120 characters, functions up to 65
  lines / 40 statements, cognitive complexity under 25, no `reflect`
  outside tests, gofmt.
- Keep the peering and sync messages compatible between a server and
  clients of the previous version, or say in the summary why not.
- Every behaviour visible to operators (annotations, flags, chart values)
  is documented in `README.md` or the chart's values.
- Unit tests next to the code (`*_test.go`) with the existing testing
  style of the package; no tests that need a cluster or root privileges
  in `go test ./...`.
- Merge conflicts with the feature branch: keep the behaviour of both
  sides; the feature branch holds tasks that were already reviewed.
