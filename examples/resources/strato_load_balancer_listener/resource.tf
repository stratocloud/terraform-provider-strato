resource "strato_load_balancer_listener" "https" {
  load_balancer_id = strato_load_balancer.web.id
  port             = 443
  backend_port     = 8443
}
