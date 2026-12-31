# What run.sh creates. Everything is new and in a project of its own.
terraform {
  required_providers {
    strato = { source = "stratocloud/strato" }
  }
}

variable "organization" { type = string }
variable "site" { type = string }
variable "name" { type = string }

variable "cpu" {
  type    = number
  default = 1
}

variable "running" {
  type    = bool
  default = true
}

data "strato_organization" "o" { name = var.organization }
data "strato_site" "s" { name = var.site }

resource "strato_project" "p" {
  name            = var.name
  organization_id = data.strato_organization.o.id
  description     = "Test of the Terraform provider. Safe to delete."
}

resource "strato_image" "ubuntu" {
  project_id   = strato_project.p.id
  name         = "ubuntu-24.04-minimal"
  architecture = "x86_64"
  source_url   = "https://cloud-images.ubuntu.com/minimal/releases/noble/release-20261211/ubuntu-24.04-minimal-cloudimg-amd64.img"
  checksum     = "998917f30f02a11770923b651ee0b8526b54096b375981b4b3d1fbf232e59b60"
}

resource "strato_network" "n" {
  project_id      = strato_project.p.id
  site_id         = data.strato_site.s.id
  name            = "test"
  subnet          = "10.213.7.0/24"
  external_access = false
}

resource "strato_security_group" "g" {
  project_id = strato_project.p.id
  name       = "test"
}

resource "strato_volume" "v" {
  project_id = strato_project.p.id
  name       = "data"
  size_gib   = 3
}

resource "strato_vm" "v" {
  project_id = strato_project.p.id
  image_id   = strato_image.ubuntu.id
  name       = "test"
  cpu        = var.cpu
  max_cpu    = 2
  memory_mib = 1024
  disk_gib   = 10
  running    = var.running

  network_interfaces = [{
    network_id         = strato_network.n.id
    security_group_ids = [strato_security_group.g.id]
  }]

  # The guest prints a line on its serial console every 5 seconds.
  user_data = <<-EOT
    #cloud-config
    write_files:
      - path: /usr/local/bin/tf-report
        permissions: "0755"
        content: |
          #!/bin/sh
          while sleep 5; do
            echo TF-REPORT cpus=$(nproc) disks=$(lsblk -dno NAME,SIZE | xargs | tr ' ' ,) ips=$(hostname -I | tr ' ' ,) > /dev/ttyS0
          done
      - path: /etc/systemd/system/tf-report.service
        content: |
          [Service]
          ExecStart=/usr/local/bin/tf-report
          [Install]
          WantedBy=multi-user.target
    runcmd:
      - [systemctl, enable, --now, tf-report.service]
  EOT
}

resource "strato_volume_attachment" "a" {
  volume_id = strato_volume.v.id
  vm_id     = strato_vm.v.id
}

output "vm_id" { value = strato_vm.v.id }
output "network_interfaces" { value = strato_vm.v.network_interfaces }
