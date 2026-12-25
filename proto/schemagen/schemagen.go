// Package schemagen generates JSON Schema files for the agent protocol. It is
// used by tests and the genschema command only; the agent binary must not import it.
package schemagen

import (
	"encoding/json"
	"reflect"

	"github.com/invopop/jsonschema"

	"go.cloud.me/test-agent/proto"
)

var rawMessageType = reflect.TypeOf(json.RawMessage{})

func types() map[string]any {
	return map[string]any{
		"frame.json":             &proto.Frame{},
		"hello.json":             &proto.Hello{},
		"challenge.json":         &proto.Challenge{},
		"auth.json":              &proto.Auth{},
		"welcome.json":           &proto.Welcome{},
		"node-config.json":       &proto.NodeConfig{},
		"heartbeat.json":         &proto.Heartbeat{},
		"task.json":              &proto.Task{},
		"ack.json":               &proto.Ack{},
		"progress.json":          &proto.Progress{},
		"result.json":            &proto.Result{},
		"cancel.json":            &proto.Cancel{},
		"result-ack.json":        &proto.ResultAck{},
		"upgrade.json":           &proto.Upgrade{},
		"error.json":             &proto.ErrorFrame{},
		"register-request.json":  &proto.RegisterRequest{},
		"register-response.json": &proto.RegisterResponse{},
		"bootstrap.json":         &proto.Bootstrap{},
		"park.json":              &proto.Park{}, // v1.5

		"params-http.json":          &proto.HTTPParams{},
		"params-ping.json":          &proto.PingParams{},
		"params-tcping.json":        &proto.TCPingParams{},
		"params-ping-stream.json":   &proto.PingStreamParams{},
		"params-tcping-stream.json": &proto.TCPingStreamParams{},
		"params-dns.json":           &proto.DNSParams{},
		"params-trace.json":         &proto.TraceParams{},
		"params-mtr.json":           &proto.MTRParams{},
		"params-pollution.json":     &proto.PollutionParams{},
		"params-doh.json":           &proto.DoHParams{},
		"params-dot.json":           &proto.DoTParams{},
		"params-doq.json":           &proto.DoTParams{}, // v1.3: doq takes the parameters of dot
		"params-tls.json":           &proto.TLSParams{},
		"params-api.json":           &proto.APIParams{},

		"result-http.json":      &proto.HTTPResult{},
		"result-ping.json":      &proto.PingResult{},
		"result-tcping.json":    &proto.TCPingResult{},
		"result-stream.json":    &proto.StreamResult{},
		"result-dns.json":       &proto.DNSResult{},
		"result-trace.json":     &proto.TraceResult{},
		"result-mtr.json":       &proto.MTRResult{},
		"result-pollution.json": &proto.PollutionResult{},
		"result-doh.json":       &proto.EncDNSResult{},
		"result-dot.json":       &proto.EncDNSResult{},
		"result-doq.json":       &proto.EncDNSResult{},
		"result-tls.json":       &proto.TLSCheckResult{},
		"result-api.json":       &proto.APIResult{},

		"progress-trace.json":  &proto.TraceHop{},
		"progress-mtr.json":    &proto.MTRRound{},
		"progress-stream.json": &proto.Sample{},
	}
}

// Schemas returns file name → indented JSON Schema ending with a newline.
func Schemas() (map[string][]byte, error) {
	r := &jsonschema.Reflector{
		AllowAdditionalProperties: false,
		ExpandedStruct:            true,
		Mapper: func(t reflect.Type) *jsonschema.Schema {
			if t == rawMessageType {
				return &jsonschema.Schema{} // any JSON value
			}
			return nil
		},
	}
	out := make(map[string][]byte)
	for name, v := range types() {
		s := r.Reflect(v)
		if name == "upgrade.json" {
			// What proto.ValidateUpgrade requires: a rollback ("rollback": true)
			// needs only its version, any other upgrade every download field.
			// Go encoders write every key either way.
			download := s.Required
			rollback := jsonschema.NewProperties()
			rollback.Set("rollback", &jsonschema.Schema{Const: true})
			s.Required = []string{"version"}
			s.If = &jsonschema.Schema{Properties: rollback, Required: []string{"rollback"}}
			s.Else = &jsonschema.Schema{Required: download}
		}
		b, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return nil, err
		}
		out[name] = append(b, '\n')
	}
	return out, nil
}
