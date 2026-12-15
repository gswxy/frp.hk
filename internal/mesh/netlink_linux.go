//go:build linux

package mesh

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"unsafe"
)

// In-process netlink configuration for Linux. The client may run
// unprivileged with CAP_NET_ADMIN granted via setcap; exec'd helpers
// like `ip` do NOT inherit file capabilities, so every helper call
// would fail with EPERM. Netlink syscalls use the process's own
// capability set, which works both as root and setcap'd.

const (
	ifaAddress = 1
	ifaLocal   = 2
	iflaMTU    = 4
	rtaDst     = 1
	rtaOif     = 4
)

// InterfaceAddress configures the TUN in-process. A helper binary would
// lose the device client's CAP_NET_ADMIN file capability on exec.
func InterfaceAddress(name, cidr string, mtu int) error {
	ip, network, err := net.ParseCIDR(cidr)
	if err != nil {
		return fmt.Errorf("mesh: bad cidr %q: %w", cidr, err)
	}
	if err := linuxAddrLink(name, ip, prefixLen(network), mtu); err != nil {
		return err
	}
	return DisableOffloads(name)
}

// linuxAddrLink assigns the address, sets the MTU and brings the
// interface up in one pass.
func linuxAddrLink(name string, ip net.IP, prefixlen, mtu int) error {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return fmt.Errorf("mesh: interface %s: %w", name, err)
	}
	c, err := nlOpen()
	if err != nil {
		return err
	}
	defer c.close()

	var addrBody []byte
	addr := ip.To4()
	family := uint8(syscall.AF_INET)
	if addr == nil {
		addr = ip.To16()
		family = syscall.AF_INET6
	}
	ifam := syscall.IfAddrmsg{
		Family:    family,
		Prefixlen: uint8(prefixlen),
		Flags:     0x80, // IFA_F_PERMANENT: a configured, not learned, address
		Index:     uint32(iface.Index),
	}
	addrBody = append(addrBody, (*[syscall.SizeofIfAddrmsg]byte)(unsafe.Pointer(&ifam))[:]...)
	addrBody = appendAttr(addrBody, ifaAddress, addr)
	addrBody = appendAttr(addrBody, ifaLocal, addr)
	if err := c.send(syscall.RTM_NEWADDR, syscall.NLM_F_ACK|syscall.NLM_F_CREATE|syscall.NLM_F_EXCL, addrBody); err != nil {
		return fmt.Errorf("mesh: netlink addr: %w", err)
	}

	var linkBody []byte
	ifim := syscall.IfInfomsg{
		Family: syscall.AF_UNSPEC,
		Index:  int32(iface.Index),
		Flags:  syscall.IFF_UP,
		Change: syscall.IFF_UP,
	}
	linkBody = append(linkBody, (*[syscall.SizeofIfInfomsg]byte)(unsafe.Pointer(&ifim))[:]...)
	var mtuBuf [4]byte
	binary.NativeEndian.PutUint32(mtuBuf[:], uint32(mtu))
	linkBody = appendAttr(linkBody, iflaMTU, mtuBuf[:])
	if err := c.send(syscall.RTM_NEWLINK, syscall.NLM_F_ACK, linkBody); err != nil {
		return fmt.Errorf("mesh: netlink link: %w", err)
	}

	// Address first, link second: the ACKs arrive in order.
	if err := c.recvAck(syscall.RTM_NEWADDR); err != nil {
		return fmt.Errorf("mesh: addr %s/%d dev %s: %w", ip, prefixlen, name, err)
	}
	if err := c.recvAck(syscall.RTM_NEWLINK); err != nil {
		return fmt.Errorf("mesh: link set dev %s up mtu %d: %w", name, mtu, err)
	}
	return nil
}

// AddRoute installs a subnet route using the current process capabilities.
func AddRoute(name, subnet string) error {
	_, ipnet, err := net.ParseCIDR(subnet)
	if err != nil {
		return fmt.Errorf("mesh: bad route %q: %w", subnet, err)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return fmt.Errorf("mesh: interface %s: %w", name, err)
	}
	c, err := nlOpen()
	if err != nil {
		return err
	}
	defer c.close()

	dst := ipnet.IP.Mask(ipnet.Mask)
	family := uint8(syscall.AF_INET)
	if dst.To4() == nil {
		family = syscall.AF_INET6
	} else {
		dst = dst.To4()
	}
	rtm := syscall.RtMsg{
		Family:   family,
		Dst_len:  uint8(prefixLen(ipnet)),
		Table:    syscall.RT_TABLE_MAIN,
		Protocol: syscall.RTPROT_BOOT,
		Scope:    syscall.RT_SCOPE_LINK,
		Type:     syscall.RTN_UNICAST,
	}
	body := (*[syscall.SizeofRtMsg]byte)(unsafe.Pointer(&rtm))[:]
	var oif [4]byte
	binary.NativeEndian.PutUint32(oif[:], uint32(iface.Index))
	body = appendAttr(body, rtaDst, dst)
	body = appendAttr(body, rtaOif, oif[:])
	if err := c.send(syscall.RTM_NEWROUTE, syscall.NLM_F_ACK|syscall.NLM_F_CREATE|syscall.NLM_F_EXCL, body); err != nil {
		return fmt.Errorf("mesh: netlink route: %w", err)
	}
	if err := c.recvAck(syscall.RTM_NEWROUTE); err != nil {
		return fmt.Errorf("mesh: route add %s dev %s: %w", subnet, name, err)
	}
	return nil
}

// ---- minimal netlink transport ----------------------------------------------

type nlConn struct {
	fd  int
	sa  *syscall.SockaddrNetlink
	seq uint32
}

func nlOpen() (*nlConn, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, fmt.Errorf("mesh: netlink socket: %w", err)
	}
	return &nlConn{fd: fd, sa: &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}}, nil
}

func (c *nlConn) close() { _ = syscall.Close(c.fd) }

func (c *nlConn) send(msgType uint16, flags uint16, body []byte) error {
	c.seq++
	h := syscall.NlMsghdr{
		Len:   uint32(syscall.SizeofNlMsghdr + len(body)),
		Type:  msgType,
		Flags: syscall.NLM_F_REQUEST | flags,
		Seq:   c.seq,
	}
	buf := make([]byte, 0, int(h.Len))
	buf = append(buf, (*[syscall.SizeofNlMsghdr]byte)(unsafe.Pointer(&h))[:]...)
	buf = append(buf, body...)
	return syscall.Sendto(c.fd, buf, 0, c.sa)
}

// recvAck reads until the ACK/error for the outstanding request. EEXIST
// is success: the address or route is already configured (re-apply).
func (c *nlConn) recvAck(msgType uint16) error {
	buf := make([]byte, 4096)
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			return err
		}
		for off := 0; off+syscall.SizeofNlMsghdr <= n; {
			h := (*syscall.NlMsghdr)(unsafe.Pointer(&buf[off]))
			if int(h.Len) < syscall.SizeofNlMsghdr || off+int(h.Len) > n {
				return errors.New("mesh: malformed netlink reply")
			}
			if h.Type == syscall.NLMSG_ERROR {
				e := (*syscall.NlMsgerr)(unsafe.Pointer(&buf[off+syscall.SizeofNlMsghdr]))
				if e.Error == 0 {
					return nil // ACK
				}
				if errors.Is(syscall.Errno(-e.Error), syscall.EEXIST) {
					return nil
				}
				return syscall.Errno(-e.Error)
			}
			off += rtaAlign(int(h.Len))
		}
	}
}

func appendAttr(b []byte, attrType uint16, data []byte) []byte {
	var hdr [4]byte
	binary.NativeEndian.PutUint16(hdr[0:2], uint16(4+len(data)))
	binary.NativeEndian.PutUint16(hdr[2:4], attrType)
	b = append(b, hdr[:]...)
	b = append(b, data...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func rtaAlign(n int) int { return (n + 3) & ^3 }

func prefixLen(ipnet *net.IPNet) int {
	ones, _ := ipnet.Mask.Size()
	return ones
}

// ethtool ioctl commands from linux/ethtool.h (ethtool_value structs).
const (
	ethtoolSTSO = 0x1f // Set TSO enable
	ethtoolSGSO = 0x24 // Set GSO enable
	ethtoolSGRO = 0x2c // Set GRO enable
)

// DisableOffloads turns off kernel segmentation offloads (TSO/GSO/GRO)
// on the mesh interface. The wireguard TUN crate enables them for its
// userspace GRO/GSO pipeline; FRP.HK ships plain MTU-sized packets, and
// with offloads on the kernel emits 64 KiB super-packets that peers
// drop (and writes of unmarked buffers get rejected) — TCP data flows
// die while small packets work. In-process ioctl so the setcap'd
// (CAP_NET_ADMIN) client never needs to exec a helper.
func DisableOffloads(name string) error {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return fmt.Errorf("mesh: offloads: %w", err)
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return fmt.Errorf("mesh: offloads socket: %w", err)
	}
	defer syscall.Close(fd)

	type ethtoolValue struct {
		Cmd  uint32
		Data uint32
	}
	set := func(cmd uint32, val uint32) error {
		ev := ethtoolValue{Cmd: cmd, Data: val}
		// ifreq: name[16] + data pointer, ioctl SIOCETHTOOL.
		var ifr [40]byte
		copy(ifr[:16], name)
		*(*uintptr)(unsafe.Pointer(&ifr[16])) = uintptr(unsafe.Pointer(&ev))
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd),
			uintptr(0x8946), uintptr(unsafe.Pointer(&ifr[0])))
		if errno != 0 {
			return fmt.Errorf("mesh: ethtool cmd %#x %s: %w", cmd, name, errno)
		}
		return nil
	}
	for _, cmd := range []uint32{ethtoolSTSO, ethtoolSGSO, ethtoolSGRO} {
		if err := set(cmd, 0); err != nil {
			return err
		}
	}
	_ = iface
	return nil
}
