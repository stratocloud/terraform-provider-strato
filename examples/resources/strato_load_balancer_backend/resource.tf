resource "strato_load_balancer_backend" "web" {
  load_balancer_id = strato_load_balancer.web.id
  vm_id            = strato_vm.web.id
}
