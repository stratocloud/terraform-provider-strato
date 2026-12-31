data "strato_image" "golden" {
  project_id = data.strato_project.shop.id
  name       = "golden"
}
