# Test on a real host

`make acceptance` uses a simulated host, where no guest runs. This test creates a real VM with its own project, image,
network, security group and volume, and changes nothing that exists. It needs Go, Terraform, `jq`, and a Strato with an
x86-64 KVM host. The control plane downloads a 245 MB Ubuntu image.

```bash
export STRATO_ENDPOINT=https://strato.example.com
export STRATO_TOKEN_COMMAND='cat ~/token'   # prints a token; it runs again for each Terraform command
export TF_VAR_organization='Default Organization' TF_VAR_site='default'

test/real-host/run.sh prepare
```

Then run these in order. Each one prints `ok:` lines or fails.

| Step | What happens | What to look for in the guest |
| --- | --- | --- |
| `create` | Creates everything. A second plan has nothing to do. | A line like `TF-REPORT cpus=1 disks=vda,10G,vdb,368K,vdc,3G ips=10.213.7.…` on the serial console every 5 seconds, about a minute after the VM starts. `vdb` is the cloud-init disk, `vdc` the volume, and the address is the one that Terraform printed |
| `grow` | Goes from 1 to 2 vCPUs without a stop. | `cpus=2`, and no new boot |
| `stop` | Stops the VM. | No more lines |
| `start` | Starts it again. | The lines come back, with the same disk and address |
| `import` | Forgets the VM and imports it by its ID. | No new boot |
| `destroy` | Deletes everything. | The project is gone in Strato |

If a step fails, `destroy` cleans up. The state is in `~/strato-tf-test`, or in `WORK`.
