resource "strato_volume" "data" {
  project_id = strato_project.shop.id
  name       = "data"
  size_gib   = 100

  lifecycle {
    prevent_destroy = true
  }
}
