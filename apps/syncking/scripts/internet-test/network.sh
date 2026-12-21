#!/usr/bin/env bash
# Builds a simulated internet with network namespaces:
#   homeA 192.168.1.10 -> rtrA (NAT, firewall, 20 Mbit uplink) 198.51.100.2 \
#                                                                            internet -- srv 198.51.100.10 (tracker+relay)
#   homeB 10.0.0.10    -> rtrB (NAT, firewall, 20 Mbit uplink) 198.51.100.3 /
set -euo pipefail
NS="inet srv rtrA rtrB homeA homeB"
for n in $NS; do ip netns del $n 2>/dev/null || true; done
for n in $NS; do ip netns add $n; ip netns exec $n ip link set lo up; done
x() { ip netns exec "$@"; }

# the "internet" is a bridge in ns inet
x inet ip link add br0 type bridge
x inet ip link set br0 up

link() { # ns ifname ip/mask  -> connects ns to the internet bridge
  ip link add "$2" type veth peer name "p-$2"
  ip link set "$2" netns "$1"
  ip link set "p-$2" netns inet
  x inet ip link set "p-$2" master br0 up
  x "$1" ip addr add "$3" dev "$2"
  x "$1" ip link set "$2" up
}
link rtrA wanA 198.51.100.2/24
link rtrB wanB 198.51.100.3/24
link srv  wanS 198.51.100.10/24

lan() { # router home ifr ifh rtr-ip home-ip
  ip link add "$3" type veth peer name "$4"
  ip link set "$3" netns "$1"; ip link set "$4" netns "$2"
  x "$1" ip addr add "$5" dev "$3"; x "$1" ip link set "$3" up
  x "$2" ip addr add "$6" dev "$4"; x "$2" ip link set "$4" up
  x "$2" ip route add default via "${5%/*}"
}
lan rtrA homeA lanA ethA 192.168.1.1/24 192.168.1.10/24
lan rtrB homeB lanB ethB 10.0.0.1/24 10.0.0.10/24

for r in rtrA rtrB; do
  wan=wan${r#rtr}
  x $r sysctl -qw net.ipv4.ip_forward=1
  # NAT and a stateful firewall: nothing unsolicited gets in from the internet
  x $r iptables -t nat -A POSTROUTING -o $wan -j MASQUERADE
  x $r iptables -A FORWARD -i $wan -m state --state ESTABLISHED,RELATED -j ACCEPT
  x $r iptables -A FORWARD -i $wan -j DROP
  x $r iptables -A INPUT -i $wan -m state --state ESTABLISHED,RELATED -j ACCEPT
  x $r iptables -A INPUT -i $wan -j DROP
  # internet conditions on the uplink
  x $r tc qdisc add dev $wan root tbf rate 20mbit burst 64kbit latency 100ms
done
x srv tc qdisc add dev wanS root tbf rate 100mbit burst 256kbit latency 100ms
echo "network up"
