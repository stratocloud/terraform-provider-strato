data "strato_network" "web" {
  project_id = data.strato_project.shop.id
  name       = "web"
}
