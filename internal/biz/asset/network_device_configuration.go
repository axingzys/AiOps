package asset

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

var (
	firewallMappingName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$")
	firewallInterface   = regexp.MustCompile("^[A-Za-z][A-Za-z0-9/.-]{0,47}$")
	firewallNATTotal    = regexp.MustCompile(`(?mi)^[\t ]*Total[\t ]*([0-9]+)[\t ]+NAT[\t ]+servers?\b`)
	firewallNATField    = regexp.MustCompile(`(?i)\b(server name|name|zone|interface|mode l2|global-start-addr|global-end-addr|inside-start-addr|inside-end-addr|global-start-port|global-end-port|inside-start-port|inside-end-port|insideport|globalvpn|insidevpn|protocol|vrrp|no-reverse|unr-route|route|vsys|id|description)[\t ]*:`)
	firewallNATPort     = regexp.MustCompile(`^([0-9]{1,5})(?:\([A-Za-z0-9_.-]+\))?$`)
)

type FirewallPortMapping struct {
	Name          string `json:"name"`
	Zone          string `json:"zone,omitempty"`
	Protocol      string `json:"protocol"`
	Interface     string `json:"interface,omitempty"`
	Address       string `json:"address,omitempty"`
	LastAddress   string `json:"lastAddress,omitempty"`
	Port          uint16 `json:"port"`
	LastPort      uint16 `json:"lastPort,omitempty"`
	InsideAddress string `json:"insideAddress,omitempty"`
	InsidePort    uint16 `json:"insidePort,omitempty"`
}

type FirewallPortMappingIntent struct {
	Name          string   `json:"name"`
	Protocol      string   `json:"protocol"`
	Interface     string   `json:"interface,omitempty"`
	Address       string   `json:"address,omitempty"`
	Port          uint16   `json:"port"`
	InsideAddress string   `json:"insideAddress"`
	InsidePort    uint16   `json:"insidePort"`
	Sources       []string `json:"sources"`
}

func (intent FirewallPortMappingIntent) Validate() error {
	if !firewallMappingName.MatchString(intent.Name) {
		return errors.New("规则名称须以字母或数字开头，最多 63 位")
	}
	if intent.Protocol != "tcp" && intent.Protocol != "udp" {
		return errors.New("请选择 TCP 或 UDP 协议")
	}
	if (intent.Interface == "") == (intent.Address == "") || intent.Port == 0 || intent.InsidePort == 0 {
		return errors.New("请选择一个外网入口，并填写内外端口")
	}
	if intent.Interface != "" && !firewallInterface.MatchString(intent.Interface) {
		return errors.New("请输入有效的出口接口名")
	}
	if intent.Address != "" {
		if err := validateFirewallIPv4(intent.Address); err != nil {
			return errors.New("请输入有效的外部 IPv4 地址")
		}
	}
	if err := validateFirewallIPv4(intent.InsideAddress); err != nil {
		return errors.New("请输入有效的内网 IPv4 地址")
	}
	if len(intent.Sources) == 0 || len(intent.Sources) > 32 {
		return errors.New("请输入允许访问的来源网段")
	}
	for _, value := range intent.Sources {
		allowed, err := netip.ParsePrefix(value)
		if err != nil || !allowed.Addr().Is4() || allowed != allowed.Masked() {
			return errors.New("来源须填写规范的 IPv4 CIDR")
		}
	}
	return nil
}

func validateFirewallIPv4(value string) error {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() {
		return errors.New("无效的 IPv4 地址")
	}
	return nil
}

func CheckFirewallPortMapping(intent FirewallPortMappingIntent, mappings, reserved []FirewallPortMapping) error {
	if err := intent.Validate(); err != nil {
		return err
	}
	for _, mapping := range mappings {
		if strings.EqualFold(mapping.Name, intent.Name) {
			return fmt.Errorf("映射名称 %s 已存在", mapping.Name)
		}
		if mapping.overlaps(intent) {
			return fmt.Errorf("外部端口与映射 %s 冲突", mapping.Name)
		}
	}
	for _, listener := range reserved {
		if listener.overlaps(intent) {
			return fmt.Errorf("外部端口与设备入口 %s 冲突", listener.Name)
		}
	}
	return nil
}

func (mapping FirewallPortMapping) overlaps(intent FirewallPortMappingIntent) bool {
	protocol := strings.ToLower(mapping.Protocol)
	if (protocol == "tcp" || protocol == "udp") && protocol != intent.Protocol {
		return false
	}
	if mapping.Port > 0 && (intent.Port < mapping.Port || int(intent.Port) > max(int(mapping.Port), int(mapping.LastPort))) {
		return false
	}
	if mapping.Interface != "" && intent.Interface != "" {
		return strings.EqualFold(mapping.Interface, intent.Interface)
	}
	if mapping.Address != "" && intent.Address != "" {
		first, err := netip.ParseAddr(mapping.Address)
		if err != nil || !first.Is4() || first.IsUnspecified() {
			return true
		}
		current, _ := netip.ParseAddr(intent.Address)
		last, err := netip.ParseAddr(mapping.LastAddress)
		if mapping.LastAddress == "" {
			last = first
		} else if err != nil || !last.Is4() || last.Compare(first) < 0 {
			return true
		}
		return first.Compare(current) <= 0 && last.Compare(current) >= 0
	}
	// A dynamic interface mapping may correspond to the requested address.
	// Both belong to the same device, so do not report the port as free.
	return true
}

// ParseHuaweiFirewallMappings rejects incomplete outputs, including a list
// cut off by terminal paging. An explicit total of zero is an empty inventory.
func ParseHuaweiFirewallMappings(output string) ([]FirewallPortMapping, error) {
	total := firewallNATTotal.FindStringSubmatch(output)
	if len(total) != 2 {
		return nil, errors.New("设备未返回完整的 NAT Server 清单")
	}
	count, err := strconv.Atoi(total[1])
	if err != nil || count < 0 || count > 4096 {
		return nil, errors.New("设备返回的映射数量无效")
	}
	var current map[string]string
	entries := make([]map[string]string, 0, count)
	// A line can contain multiple fields. Use the next label as the end of
	// the current value, rather than splitting on spaces or colons.
	for _, line := range strings.Split(output, "\n") {
		parts := firewallNATField.FindAllStringSubmatchIndex(line, -1)
		for i, field := range parts {
			key := strings.ToLower(line[field[2]:field[3]])
			end := len(line)
			if i+1 < len(parts) {
				end = parts[i+1][0]
			}
			value := strings.TrimSpace(line[field[1]:end])
			if key == "server name" || key == "name" {
				current = map[string]string{"name": value}
				entries = append(entries, current)
			} else if current != nil {
				current[key] = value
			}
		}
	}
	if len(entries) != count {
		return nil, errors.New("设备映射清单的行数与总数不一致")
	}
	result := make([]FirewallPortMapping, 0, count)
	for _, entry := range entries {
		first, err := parseFirewallMappingPort(entry["global-start-port"])
		if err != nil {
			return nil, err
		}
		last, err := parseFirewallMappingPort(entry["global-end-port"])
		if err != nil || (last != 0 && (first == 0 || last < first)) {
			return nil, errors.New("设备映射的外部端口范围无效")
		}
		inside := entry["inside-start-port"]
		if inside == "" {
			inside = entry["insideport"]
		}
		target, err := parseFirewallMappingPort(inside)
		if err != nil {
			return nil, err
		}
		if entry["name"] == "" || entry["protocol"] == "" {
			return nil, errors.New("设备映射缺少名称或协议")
		}
		// A missing external port field is distinct from an explicit
		// placeholder, which denotes a mapping without a port restriction.
		if _, ok := entry["global-start-port"]; !ok {
			return nil, errors.New("设备映射缺少外部端口字段")
		}
		iface := cleanFirewallValue(entry["interface"])
		if iface != "" && !firewallInterface.MatchString(iface) {
			return nil, errors.New("设备映射的出口接口格式无效")
		}
		result = append(result, FirewallPortMapping{
			Name: entry["name"], Zone: cleanFirewallValue(entry["zone"]), Interface: iface,
			Address: cleanFirewallValue(entry["global-start-addr"]), LastAddress: cleanFirewallValue(entry["global-end-addr"]),
			Port: first, LastPort: last, InsideAddress: cleanFirewallValue(entry["inside-start-addr"]),
			InsidePort: target, Protocol: strings.ToLower(entry["protocol"]),
		})
	}
	return result, nil
}

func parseFirewallMappingPort(value string) (uint16, error) {
	if cleanFirewallValue(value) == "" {
		return 0, nil
	}
	port := firewallNATPort.FindStringSubmatch(value)
	if port == nil {
		return 0, errors.New("设备映射的端口格式无效")
	}
	n, err := strconv.ParseUint(port[1], 10, 16)
	if err != nil {
		return 0, errors.New("设备映射的端口格式无效")
	}
	return uint16(n), nil
}

func cleanFirewallValue(value string) string {
	if strings.Trim(value, "- ") == "" {
		return ""
	}
	return value
}
