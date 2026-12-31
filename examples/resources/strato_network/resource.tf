data "strato_site" "main" {}

resource "strato_network" "web" {
  project_id  = strato_project.shop.id
  site_id     = data.strato_site.main.id
  name        = "web"
  subnet      = "10.20.0.0/24"
  dns_servers = ["9.9.9.9", "2620:fe::fe"]
}
