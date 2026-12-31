# Terraform provider for Strato

Manages [Strato](https://github.com/samcat116/strato) with Terraform: projects, images, networks, security groups, VMs,
volumes, load balancers and floating IPs.

```terraform
terraform {
  required_providers {
    strato = {
      source = "stratocloud/strato"
    }
  }
}

provider "strato" {
  endpoint           = "https://strato.example.com"
  service_account_id = "5f0c4f3e-8f0d-4c55-9d0a-3f1d1c1b7a10"
}
```

[docs/index.md](docs/index.md) says how to sign in, from CI without a stored secret or from your own machine. Every
resource and data source has a page beside it.

The provider is not in the Terraform Registry yet. Until then, build it with `go build` and point Terraform at it with a
[development override](https://developer.hashicorp.com/terraform/cli/config/config-file#development-overrides-for-provider-developers)
for `stratocloud/strato`.

## Good to know

- Terraform waits until a host has carried out a change, and fails with Strato's own reason if the host can't.
- A VM starts when it is created, and `running` says whether it should run. If someone stops it, the next apply starts it.
- Some changes of a running VM need a stop, such as fewer vCPUs. The plan fails and says so, unless
  `allow_stopping_for_update` is on.
- Replacing a VM replaces its disk. Keep data on a `strato_volume`.
- `user_data` is in Terraform's state in clear text, so it's no place for secrets.

## Development

It needs the Go version in `go.mod` and Terraform.

| Command | What it does |
| --- | --- |
| `make test` | Unit tests |
| `make acceptance` | Tests against a real control plane, which it starts in Docker |
| `make lint` | Formatting, `go vet` and `staticcheck` |
| `make docs` | Writes `docs/` from the schemas, `templates/` and `examples/` |

`test/control-plane/up.sh` starts the published control plane, with the published agent as a simulated host. VMs and volumes
go through their whole life cycle there, but no guest ever runs. `STRATO_VERSION=main-<commit>` picks another build.
`docker compose --profile agent down --volumes` in that folder stops it.

[test/real-host](test/real-host/README.md) is a test by hand on a Strato with a real host, where a guest does boot.

`internal/client` has only the fields that the provider uses. One test compares them with the OpenAPI document that the
control plane serves, so a field that Strato renames fails the nightly run.

A tag such as `v0.1.0` starts the release workflow. It needs the secrets `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE`.

## License

[MPL-2.0](LICENSE)
