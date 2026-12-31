resource "strato_image" "ubuntu" {
  project_id         = strato_project.shop.id
  name               = "ubuntu-26.04"
  source_url         = "https://cloud-images.ubuntu.com/releases/26.04/release/ubuntu-26.04-server-cloudimg-amd64.img"
  architecture       = "x86_64"
  default_cpu        = 2
  default_memory_mib = 2048
  default_disk_gib   = 20
}
