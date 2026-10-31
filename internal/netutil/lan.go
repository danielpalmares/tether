// Package netutil descobre o endereço pelo qual a TV alcança este host.
package netutil

import (
	"net"
	"strings"
)

// LANAddress devolve o IP que a TV deve usar para alcançar o host.
//
// A abordagem ingênua — abrir um socket para 8.8.8.8 e ler o endereço local —
// devolve o IP da rota padrão, que numa máquina com VPN ativa é o IP da VPN
// (medido: 10.5.0.2 do NordLynx). A TV está na LAN e não alcança esse endereço,
// então o painel anunciava um endereço inútil. Aqui varremos as interfaces e
// escolhemos um IP de rede privada em interface física ativa, ignorando
// túneis/VPN e adaptadores virtuais.
func LANAddress() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return fallbackAddress()
	}

	var candidates []Candidate
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				candidates = append(candidates, Candidate{Interface: iface.Name, IP: ipNet.IP})
			}
		}
	}
	if ip := PickLANAddress(candidates); ip != "" {
		return ip
	}
	return fallbackAddress()
}

// Candidate é um endereço de uma interface ativa.
type Candidate struct {
	Interface string
	IP        net.IP
}

// PickLANAddress escolhe, entre os candidatos, o IPv4 privado de interface
// física mais provável de ser a LAN da TV. Devolve "" se não houver nenhum.
func PickLANAddress(candidates []Candidate) string {
	var best string
	for _, c := range candidates {
		if IsVirtualInterface(c.Interface) {
			continue
		}
		ip := c.IP.To4()
		if ip == nil || !ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			continue
		}
		// Preferimos 192.168.x.x — a faixa doméstica típica, onde a TV está.
		if ip[0] == 192 && ip[1] == 168 {
			return ip.String()
		}
		if best == "" {
			best = ip.String()
		}
	}
	return best
}

// virtualInterfaceTokens identificam adaptadores que não levam à LAN: VPNs,
// túneis, hypervisors e pontes de contêiner.
var virtualInterfaceTokens = []string{
	"vpn", "nordlynx", "wireguard", "tailscale", "zerotier", "tap", "tun",
	"virtualbox", "vmware", "hyper-v", "vethernet", "docker", "wsl", "loopback",
}

// IsVirtualInterface diz se o nome da interface é de um adaptador virtual.
func IsVirtualInterface(name string) bool {
	n := strings.ToLower(name)
	for _, bad := range virtualInterfaceTokens {
		if strings.Contains(n, bad) {
			return true
		}
	}
	return false
}

// fallbackAddress usa a rota padrão. Não envia nada: um Dial UDP só resolve
// a rota local.
func fallbackAddress() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}
