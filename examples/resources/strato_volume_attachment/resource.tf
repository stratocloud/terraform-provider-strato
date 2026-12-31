resource "strato_volume_attachment" "data" {
  volume_id = strato_volume.data.id
  vm_id     = strato_vm.web.id
}
