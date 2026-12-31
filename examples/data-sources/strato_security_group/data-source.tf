data "strato_security_group" "default" {
  project_id = data.strato_project.shop.id
  name       = "default"
}
