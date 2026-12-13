package redact

import (
	"strings"
	"testing"
)

func TestMaskSensitiveRedactsSupportedSecrets(t *testing.T) {
	input := strings.Join([]string{
		`password=plain-password`,
		`passwd: "plain-passwd"`,
		`pwd='plain-pwd'`,
		`token=plain-token`,
		`secret=plain-secret`,
		`api_key=plain-api-key`,
		`apikey=plain-apikey`,
		`access_key=plain-access-key`,
		`secret_key=plain-secret-key`,
		`Authorization: Bearer plain-authorization`,
		`Cookie: session=plain-cookie`,
		`mysql://root:plain-mysql@10.0.0.12:3306/opshub`,
		`postgres://ops:plain-postgres@10.0.0.21:5432/opshub`,
		`redis://:plain-redis@10.0.0.22:6379/0`,
		`mongodb://ops:plain-mongo@10.0.0.23:27017/opshub`,
		`mysql -uroot -pplain-cli-password opshub`,
		`contact zhangsan@example.com or 13800138000`,
		"-----BEGIN OPENSSH PRIVATE KEY-----\nplain-private-key\n-----END OPENSSH PRIVATE KEY-----",
		`connection failed from 10.0.0.99`,
	}, "\n")

	got := MaskSensitive(input)

	for _, leaked := range []string{
		"plain-password",
		"plain-passwd",
		"plain-pwd",
		"plain-token",
		"plain-secret",
		"plain-api-key",
		"plain-apikey",
		"plain-access-key",
		"plain-secret-key",
		"plain-authorization",
		"plain-cookie",
		"plain-mysql",
		"plain-postgres",
		"plain-redis",
		"plain-mongo",
		"plain-cli-password",
		"zhangsan@example.com",
		"13800138000",
		"plain-private-key",
	} {
		if strings.Contains(got, leaked) {
			t.Fatalf("MaskSensitive leaked sensitive sample")
		}
	}

	if !strings.Contains(got, "10.0.0.99") {
		t.Fatal("MaskSensitive should keep IP addresses by default")
	}
}
