package mesh

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
)

// nopLogger silently drops messages (tests).
type nopLogger struct{}

func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}

// isTunRetry reports transient TUN read conditions that should be retried.
func isTunRetry(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "timed out") || strings.Contains(s, "i/o timeout") ||
		strings.Contains(s, "no buffer space")
}

// InterfaceAddress assigns the virtual IP to the mesh TUN interface and
// brings it up. Linux configures in-process over netlink so an
// unprivileged client holding CAP_NET_ADMIN (setcap) works — exec'd
// helpers do not inherit file capabilities. Other platforms use the
// standard configuration tool and expect to run privileged
// (root/administrator/service).
func InterfaceAddress(name, cidr string, mtu int) error {
	if name == "" {
		return errors.New("mesh: empty interface name")
	}
	// Strip any host bits the server rendered (e.g. 100.78.0.5/16).
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return fmt.Errorf("mesh: bad cidr %q: %w", cidr, err)
	}
	bits, _ := ipnet.Mask.Size()
	switch runtime.GOOS {
	case "linux":
		if err := linuxAddrLink(name, ip, bits, mtu); err != nil {
			return err
		}
		// Kernel offloads must be off for a plain-packet data plane (see
		// DisableOffloads). Best effort: older kernels may refuse.
		if err := DisableOffloads(name); err != nil {
			return fmt.Errorf("mesh: %w", err)
		}
		return nil
	case "darwin":
		// macOS utun interfaces take their address as a /32 peer route form.
		return runAll(
			[]string{"ifconfig", name, ip.String(), ip.String(), "up"},
			[]string{"ifconfig", name, "mtu", fmt.Sprint(mtu)},
		)
	case "windows":
		mask := "255.255.255.255"
		if m := ipnet.Mask; len(m) == net.IPv6len || ip.To4() == nil {
			// IPv6 mesh: netsh uses prefix length directly.
			return runAll(
				[]string{"netsh", "interface", "ipv6", "set", "address", fmt.Sprintf("interface=%s", name), ip.String()},
			)
		} else {
			mask = dottedMask(m)
		}
		return runAll(
			[]string{"netsh", "interface", "ip", "set", "address", "name=" + name, "source=static",
				"address=" + ip.String(), "mask=" + mask, "gateway=none"},
		)
	case "freebsd":
		return runAll(
			[]string{"ifconfig", name, "inet", fmt.Sprintf("%s/%d", ip, bits), ip.String(), "up"},
			[]string{"ifconfig", name, "mtu", fmt.Sprint(mtu)},
		)
	case "openbsd":
		return runAll(
			[]string{"ifconfig", name, fmt.Sprintf("%s/%d", ip, bits), "up"},
			[]string{"ifconfig", name, "mtu", fmt.Sprint(mtu)},
		)
	default:
		return fmt.Errorf("mesh: address configuration not implemented for %s", runtime.GOOS)
	}
}

// AddRoute installs one routed subnet toward the mesh interface. Used for
// gateway-mode subnets the local operator opted into.
func AddRoute(name, subnet string) error {
	_, _, err := net.ParseCIDR(subnet)
	if err != nil {
		return fmt.Errorf("mesh: bad route %q: %w", subnet, err)
	}
	switch runtime.GOOS {
	case "linux":
		return linuxRouteAdd(name, subnet)
	case "darwin":
		return run("route", "-n", "add", "-net", subnet, "-interface", name)
	case "windows":
		return run("route", "ADD", subnet, "MASK", "255.255.255.0", "0.0.0.0", "METRIC", "5", "IF", "1") // best effort; refined per release testing
	case "freebsd", "openbsd":
		return run("route", "add", "-net", subnet, "-interface", name)
	default:
		return fmt.Errorf("mesh: route add not implemented for %s", runtime.GOOS)
	}
}

func runAll(cmds ...[]string) error {
	for _, c := range cmds {
		if err := run(c[0], c[1:]...); err != nil {
			return err
		}
	}
	return nil
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mesh: %s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func dottedMask(m net.IPMask) string {
	return net.IP(m).String()
}
