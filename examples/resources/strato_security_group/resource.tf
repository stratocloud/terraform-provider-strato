resource "strato_security_group" "web" {
  project_id  = strato_project.shop.id
  name        = "web"
  description = "Web servers"
}
