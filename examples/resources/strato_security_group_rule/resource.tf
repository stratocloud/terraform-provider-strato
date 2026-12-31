resource "strato_security_group_rule" "https" {
  for_each = { ipv4 = "0.0.0.0/0", ipv6 = "::/0" }

  security_group_id = strato_security_group.web.id
  direction         = "ingress"
  ethertype         = each.key
  protocol          = "tcp"
  port_min          = 443
  port_max          = 443
  remote_cidr       = each.value
}

# Everything that the VMs send.
resource "strato_security_group_rule" "out" {
  for_each = toset(["ipv4", "ipv6"])

  security_group_id = strato_security_group.web.id
  direction         = "egress"
  ethertype         = each.key
}
