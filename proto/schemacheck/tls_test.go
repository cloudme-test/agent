package schemacheck

import (
	"testing"

	"go.cloud.me/test-agent/proto"
)

// The TLS inspection's parameters and result.
func TestTLSSchemas(t *testing.T) {
	if got := ResultSchemaFile(proto.KindTLS); got != "result-tls.json" {
		t.Errorf("ResultSchemaFile(tls) = %q", got)
	}
	if ProgressSchemaFile(proto.KindTLS) != "" {
		t.Error("tls sends no progress")
	}
	for _, doc := range []string{
		`{"host":"example.com","port":443,"timeout_ms":20000}`,
		`{"host":"192.0.2.1","port":587,"tls_name":"mail.example.com","starttls":"smtp","timeout_ms":20000}`,
	} {
		if err := ValidateFile("params-tls.json", []byte(doc)); err != nil {
			t.Errorf("params-tls.json %s: %v", doc, err)
		}
	}
	if err := ValidateFile("params-tls.json", []byte(`{"host":"example.com","port":443,"timeout_ms":1,"sni":"x"}`)); err == nil {
		t.Error("params-tls.json accepts an unknown field")
	}
	full := `{"server":{"host":"example.com","ip":"192.0.2.1","port":443,"sni":"example.com"},"starttls":"smtp",` +
		`"timing":{"dns_ms":1,"connect_ms":2,"starttls_ms":5,"tls_ms":3,"total_ms":20},` +
		`"tls":{"version":"TLS 1.3","cipher":"TLS_AES_128_GCM_SHA256","alpn":"h2","certs":[],"verified":false,"leaf_spki":"k"},` +
		`"verify_error":"expired","group":"X25519MLKEM768",` +
		`"versions":[{"version":"TLS 1.3","support":"yes","cipher":"TLS_AES_128_GCM_SHA256"},{"version":"TLS 1.0","support":"unknown","reason":"tls_reset"}],` +
		`"chain":["MIIB"],"ocsp":"MIIC","scts":["AA=="]}`
	failed := `{"server":{"host":"example.com","port":443},"timing":{"dns_ms":1,"connect_ms":0,"starttls_ms":0,"tls_ms":0,"total_ms":1},"versions":[]}`
	for _, doc := range []string{full, failed} {
		if err := ValidateFile("result-tls.json", []byte(doc)); err != nil {
			t.Errorf("result-tls.json: %v\n%s", err, doc)
		}
	}
}
