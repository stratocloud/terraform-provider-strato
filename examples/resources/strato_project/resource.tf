data "strato_organization" "main" {}

resource "strato_project" "shop" {
  name            = "shop"
  description     = "The web shop"
  organization_id = data.strato_organization.main.id
  labels = {
    team = "web"
  }
}
