# The only organization that you have access to
data "strato_organization" "main" {}

data "strato_organization" "acme" {
  name = "Acme"
}
