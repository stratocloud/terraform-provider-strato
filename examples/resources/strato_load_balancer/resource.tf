resource "strato_load_balancer" "web" {
  project_id = strato_project.shop.id
  network_id = strato_network.web.id
  name       = "web"
  protocol   = "tcp"

  health_check = {
    enabled = true
  }
}
