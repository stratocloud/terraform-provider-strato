terraform {
  required_providers {
    strato = {
      source = "stratocloud/strato"
    }
  }
}

# Signs in as a service account. GitHub Actions gives the job a token for it, so
# there is no secret to store.
provider "strato" {
  endpoint           = "https://strato.example.com"
  service_account_id = "5f0c4f3e-8f0d-4c55-9d0a-3f1d1c1b7a10"
}
