resource "strato_floating_ip_attachment" "web" {
  floating_ip_id   = strato_floating_ip.web.id
  load_balancer_id = strato_load_balancer.web.id
}
