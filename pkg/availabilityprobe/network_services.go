package availabilityprobe

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/gosnmp/gosnmp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func ntpProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "NTP 服务无响应或返回无效时间"}
	conn, e := c.dialContext(ctx, "udp", c.Target)
	if e != nil {
		return fail
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	const epoch = 2208988800
	request := make([]byte, 48)
	request[0] = 0x23
	t1 := time.Now()
	binary.BigEndian.PutUint32(request[40:], uint32(t1.Unix()+epoch))
	binary.BigEndian.PutUint32(request[44:], uint32((uint64(t1.Nanosecond())<<32)/1e9))
	if _, e = conn.Write(request); e != nil {
		return fail
	}
	response := make([]byte, 512)
	n, e := conn.Read(response)
	t4 := time.Now()
	if e != nil || n < 48 || response[0]&7 != 4 || response[0]>>6 == 3 || !bytes.Equal(response[24:32], request[40:48]) {
		return fail
	}
	dispersion := float64(binary.BigEndian.Uint32(response[8:12])) / 65536 * 1000
	if dispersion >= c.Options.NTPMaxDispersion {
		return Result{Status: "abnormal", Message: fmt.Sprintf("NTP 根离散度 %.3f ms 超过阈值", dispersion), Observed: fmt.Sprintf("%.3f ms", dispersion)}
	}
	stratum := int(response[1])
	if stratum < 1 || stratum >= c.Options.NTPMaxStratum || stratum >= 16 {
		return Result{Status: "abnormal", Message: fmt.Sprintf("NTP 同步层级 %d 不符合条件", stratum), Observed: strconv.Itoa(stratum)}
	}
	parse := func(b []byte) time.Time {
		return time.Unix(int64(binary.BigEndian.Uint32(b))-epoch, int64((uint64(binary.BigEndian.Uint32(b[4:]))*1e9)>>32))
	}
	t2, t3 := parse(response[32:40]), parse(response[40:48])
	if t2.Unix() < 0 || t3.Before(t2) {
		return fail
	}
	offset := float64(t2.Sub(t1)+t3.Sub(t4)) / float64(2*time.Millisecond)
	r := Result{Status: "normal", Message: fmt.Sprintf("时间偏差 %.3f ms，同步层级 %d", offset, stratum), Observed: fmt.Sprintf("%.3f ms", offset), Value: &offset}
	if math.Abs(offset) >= c.Options.NTPMaxOffset {
		r.Status = "abnormal"
		r.Message = "NTP 时间偏差超过阈值"
	}
	return r
}

func sftpProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "SFTP 连接、认证或路径检查失败"}
	var auth ssh.AuthMethod
	if c.AuthMethod == "ssh_key" {
		var signer ssh.Signer
		var e error
		if c.Passphrase != "" {
			signer, e = ssh.ParsePrivateKeyWithPassphrase([]byte(c.PrivateKey), []byte(c.Passphrase))
		} else {
			signer, e = ssh.ParsePrivateKey([]byte(c.PrivateKey))
		}
		if e != nil {
			return Result{Status: "unknown", Message: "SFTP 私钥配置无效"}
		}
		auth = ssh.PublicKeys(signer)
	} else {
		auth = ssh.Password(c.Password)
	}
	config := &ssh.ClientConfig{User: c.Username, Auth: []ssh.AuthMethod{auth}, Timeout: time.Duration(c.Timeout) * time.Second, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if c.Options.SSHHostKey != "" && ssh.FingerprintSHA256(key) != c.Options.SSHHostKey {
			return fmt.Errorf("host key mismatch")
		}
		return nil
	}}
	conn, e := c.dialContext(ctx, "tcp", c.Target)
	if e != nil {
		return fail
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	cc, ch, req, e := ssh.NewClientConn(conn, c.Target, config)
	if e != nil {
		return fail
	}
	client := ssh.NewClient(cc, ch, req)
	defer client.Close()
	sc, e := sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(1))
	if e != nil {
		return fail
	}
	defer sc.Close()
	if c.Options.SFTPPath != "" {
		if _, e = sc.Stat(c.Options.SFTPPath); e != nil {
			return fail
		}
	}
	return Result{Status: "normal", Message: "SFTP 认证及路径检查正常", Observed: "连接正常"}
}

func smtpProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "SMTP 连接、TLS 或认证检查失败"}
	host, _, _ := net.SplitHostPort(c.Target)
	conn, e := c.dialContext(ctx, "tcp", c.Target)
	if e != nil {
		return fail
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}
	tc, e := probeTLS(c, host)
	if e != nil {
		return Result{Status: "unknown", Message: "TLS 凭据配置无效"}
	}
	if c.Options.SMTPMode == "tls" {
		tlsConn := tls.Client(conn, tc)
		if tlsConn.HandshakeContext(ctx) != nil {
			return fail
		}
		conn = tlsConn
	}
	client, e := smtp.NewClient(conn, host)
	if e != nil {
		return fail
	}
	defer client.Close()
	if client.Hello("opshub.local") != nil {
		return fail
	}
	if c.Options.SMTPMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return Result{Status: "abnormal", Message: "SMTP 不支持 STARTTLS"}
		}
		if client.StartTLS(tc) != nil {
			return fail
		}
	}
	if c.Username != "" {
		if client.Auth(smtp.PlainAuth("", c.Username, c.Password, host)) != nil {
			return fail
		}
	}
	return Result{Status: "normal", Message: "SMTP 协议检查正常", Observed: "EHLO 成功"}
}

func mqttProbe(ctx context.Context, c Config) Result {
	fail := Result{Status: "abnormal", Message: "MQTT 连接、认证或订阅检查失败"}
	host, _, _ := net.SplitHostPort(c.Target)
	b := make([]byte, 12)
	if _, e := rand.Read(b); e != nil {
		return Result{Status: "unknown", Message: "无法初始化 MQTT 检测"}
	}
	scheme := "tcp"
	if c.Options.TLSEnabled {
		scheme = "ssl"
	}
	opts := mqtt.NewClientOptions().AddBroker(scheme + "://" + c.Target).SetClientID("opshub-" + hex.EncodeToString(b)).SetAutoReconnect(false).SetConnectRetry(false).SetCleanSession(true).SetConnectTimeout(time.Duration(c.Timeout) * time.Second).SetWriteTimeout(time.Duration(c.Timeout) * time.Second).SetKeepAlive(15 * time.Second)
	if c.Username != "" {
		opts.SetUsername(c.Username)
	}
	if c.Password != "" {
		opts.SetPassword(c.Password)
	}
	if c.Options.TLSEnabled {
		tc, e := probeTLS(c, host)
		if e != nil {
			return Result{Status: "unknown", Message: "TLS 凭据配置无效"}
		}
		opts.SetTLSConfig(tc)
	}
	if c.DialContext != nil {
		opts.SetCustomOpenConnectionFn(func(uri *url.URL, opts mqtt.ClientOptions) (net.Conn, error) {
			if opts.TLSConfig != nil {
				return c.dialTLS(ctx, "tcp", uri.Host, opts.TLSConfig)
			}
			return c.DialContext(ctx, "tcp", uri.Host)
		})
	}
	messages := make(chan string, 1)
	opts.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
		if len(m.Payload()) <= MaxBody {
			select {
			case messages <- string(m.Payload()):
			default:
			}
		}
	})
	client := mqtt.NewClient(opts)
	defer client.Disconnect(0)
	wait := func(t mqtt.Token) bool {
		select {
		case <-ctx.Done():
			return false
		case <-t.Done():
			return t.Error() == nil
		}
	}
	if !wait(client.Connect()) {
		return fail
	}
	if c.Options.MQTTMode != "message" {
		return Result{Status: "normal", Message: "MQTT 连接认证正常", Observed: "CONNACK 成功"}
	}
	if !wait(client.Subscribe(c.Options.Topic, 0, nil)) {
		return fail
	}
	select {
	case <-ctx.Done():
		return Result{Status: "abnormal", Message: "MQTT 在超时内未收到主题消息"}
	case msg := <-messages:
		r := Result{Status: "normal", Message: "MQTT 主题消息符合条件", Observed: ObservedText(msg)}
		if c.Options.Keyword != "" && strings.Contains(msg, c.Options.Keyword) == c.Options.InvertKeyword {
			r.Status = "abnormal"
			r.Message = "MQTT 主题消息不符合条件"
		}
		return r
	}
}

func snmpSession(ctx context.Context, c Config) *gosnmp.GoSNMP {
	host, port, _ := net.SplitHostPort(c.Target)
	p, _ := strconv.Atoi(port)
	s := &gosnmp.GoSNMP{Target: host, Port: uint16(p), Transport: "udp", Version: gosnmp.Version2c, Community: c.Password, Timeout: time.Duration(c.Timeout) * time.Second, Retries: 0, MaxOids: 1, Context: ctx}
	if c.Options.SNMPVersion == "1" {
		s.Version = gosnmp.Version1
	}
	if c.Options.SNMPVersion == "3" {
		s.Version = gosnmp.Version3
		s.SecurityModel = gosnmp.UserSecurityModel
		s.ContextName = c.Options.SNMPContext
		s.MsgFlags = map[string]gosnmp.SnmpV3MsgFlags{"noAuthNoPriv": gosnmp.NoAuthNoPriv, "authNoPriv": gosnmp.AuthNoPriv, "authPriv": gosnmp.AuthPriv}[c.Options.SNMPLevel]
		s.SecurityParameters = &gosnmp.UsmSecurityParameters{UserName: c.Username, AuthenticationProtocol: map[string]gosnmp.SnmpV3AuthProtocol{"MD5": gosnmp.MD5, "SHA": gosnmp.SHA, "SHA256": gosnmp.SHA256, "SHA512": gosnmp.SHA512}[c.Options.SNMPAuth], AuthenticationPassphrase: c.Password, PrivacyProtocol: map[string]gosnmp.SnmpV3PrivProtocol{"DES": gosnmp.DES, "AES": gosnmp.AES, "AES256": gosnmp.AES256}[c.Options.SNMPPrivacy], PrivacyPassphrase: c.Passphrase}
	}
	return s
}

func snmpProbe(ctx context.Context, c Config) Result {
	s := snmpSession(ctx, c)
	fail := Result{Status: "abnormal", Message: "SNMP 连接、认证或 OID 读取失败"}
	if s.Connect() != nil {
		return fail
	}
	defer s.Conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = s.Conn.SetDeadline(d)
	}
	packet, e := s.Get([]string{c.Options.SNMPOID})
	if e != nil || packet.Error != gosnmp.NoError || len(packet.Variables) != 1 {
		return fail
	}
	v := packet.Variables[0]
	if v.Type == gosnmp.NoSuchObject || v.Type == gosnmp.NoSuchInstance || v.Type == gosnmp.EndOfMibView {
		return fail
	}
	var value any = v.Value
	if b, ok := value.([]byte); ok {
		value = string(b)
	}
	return scalarResult(value, c, "SNMP OID 读取正常")
}
