data "strato_floating_ip_pool" "public" {
  name = "public"
}

resource "strato_floating_ip" "web" {
  project_id = strato_project.shop.id
  pool_id    = data.strato_floating_ip_pool.public.id
}
