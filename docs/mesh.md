# Set up a virtual network

[简体中文](mesh.zh-CN.md) · [Device enrollment](enroll-devices.md) · [Security model](security.md)

**Experimental.** The mesh carries IP packets through a TUN interface. Use it for devices you administer. To expose just one service to another device, a [private entry](private-access.md) needs fewer privileges.

A cross-network check between Linux TUN interfaces transferred one 18 MiB file over a relayed TCP connection. SHA-256 matched at both ends, with no observed reconnect or framing error. This single run covers the relay path. Long-term reliability and other OS combinations remain unverified.

## Start with two Linux devices

1. Verify ordinary enrollment and set `p2p = true` on both clients. Restart each changed client. Confirm its control session is online.
2. Verify that each device has `/dev/net/tun` and the client process has permission to create and configure a TUN interface. On Linux it needs effective `CAP_NET_ADMIN`. An executable's file capability may have no effect under `NoNewPrivileges`. Recheck after upgrades. Ordinary TCP and HTTP forwarding do not need TUN.
3. Open **Virtual network**. Check that the default IPv4 prefix `100.78.0.0/16` conflicts with neither your LAN nor any installed route. If necessary, use the parameters API below to change the prefix before joining devices. The default MTU is 1180. IPv6 mesh address allocation is unsupported.
4. Enable the network and add each device. Record the two virtual addresses. Confirm that the client log shows `mesh network joined` and the OS has a virtual interface, normally `frphk0` on Linux.
5. Test both directions. Substitute the other device's assigned address for the example below. A successful ping proves ICMP reachability. Verify an actual service next.

```sh
ip -brief address show dev frphk0
ip route get 100.78.0.3
ping -c 4 100.78.0.3
```

A device can be online while its TUN setup failed. If the client reports `operation not permitted`, inspect its effective capabilities, container device policy and service restrictions. If an interface is busy, check whether an earlier instance still owns it. Keep the application and device logs for both ends.

## Identify the path

Check the peer path in the console or the authenticated `GET /api/stats/direct` response. For direct connectivity the clients need UDP reachability and compatible NAT mappings. The server can relay packets when a direct path is unavailable. Use **Relay all traffic through the server** on the virtual network to test a relayed link, then verify the actual peer path on both sides. The server-wide `relay_only` policy also affects private device links.

To check a sustained transfer, serve a non-sensitive test file of at least 17 MiB on one device's virtual IP, download it over that IP from the other device, and compare SHA-256 at both ends. Repeat on the other path. Record the route, file size, elapsed time and any reconnects. A local framing test alone cannot establish real TUN or WAN reliability.

## Advertise a subnet

A member can advertise a LAN prefix such as `192.0.2.0/24`. Enter the full comma-separated list of CIDRs on its row and save. An empty list withdraws the routes. The server rejects overlaps within the list, with the virtual network or with another gateway's claims. Packet forwarding inside the mesh selects the longest matching prefix.

A route announcement describes where to send packets inside the mesh. Separately check host routes into TUN, gateway forwarding policy, destination firewall and the return route from the target LAN. Automatic gateway setup across operating systems is unverified. Test a single destination you control before widening access.

## Manage policy through the API

Use the authenticated console session with `X-FRPHK-Requested-By: console` on changes. Read `GET /api/mesh` first. Keep a copy of existing lists before replacing them. Specify `relay_only` explicitly on parameter updates because omission resets it to `false`.

| Request | Meaning |
| --- | --- |
| `POST /api/mesh/params` | Set `cidr`, `mtu` and `relay_only`. Changing the CIDR requires removing all members |
| `POST /api/mesh/members/{id}/routes` | Replace that member's `subnets` array |
| `POST /api/mesh/acls` | Replace the network's `acls` array |

The default policy allows traffic. A matching deny takes precedence over an allow. Match on source device ID or `*`, destination CIDR, TCP/UDP/ICMP protocol and optional destination port. Rules below apply to IPv4. The example blocks TCP port 22 to a test subnet from every member.

```json
{
  "acls": [
    {
      "source_peer": "*",
      "dest_cidr": "192.0.2.0/24",
      "proto": "tcp",
      "port": 22,
      "action": "deny"
    }
  ]
}
```

Check both a blocked flow and a permitted control flow. Keep host firewalls and application authentication in place. Restore the previous ACL list after testing. To dismantle the test network, withdraw advertised routes, remove members, then disable the network and verify interface cleanup.
