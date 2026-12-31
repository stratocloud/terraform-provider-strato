resource "strato_vm" "web" {
  project_id = strato_project.shop.id
  image_id   = strato_image.ubuntu.id
  name       = "web-1"

  cpu            = 2
  max_cpu        = 8
  memory_mib     = 4096
  max_memory_mib = 16384
  disk_gib       = 40

  network_interfaces = [{
    network_id         = strato_network.web.id
    security_group_ids = [strato_security_group.web.id]
  }]

  ssh_public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA... you@laptop"
  user_data      = <<-EOT
    #cloud-config
    packages: [nginx]
  EOT
}

output "web_address" {
  value = strato_vm.web.network_interfaces[0].ipv4_address
}
