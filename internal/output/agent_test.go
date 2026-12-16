package output

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentDocuments(t *testing.T) {
	for _, tc := range []struct{ cmd, raw, want string }{
		{"dva ls", `{"b":{},"a":{}}`, `"names":["a"]`},
		{"dva manifest", `{"ci_profiles":{"a":{},"b":{}}}`, `"omitted":1`},
		{"dva ci queue drain", `{"candidates":[1,2],"exit_code":3}`, `"omitted":{"candidates":1}`},
		{"dva ci logs", `{"log":"one\ntwo\n","run_id":"id"}`, `"log":"two\n"`},
		{"dva ci", `{"id":"run","status":"failed","attestation":{},"steps":[{"name":"a","status":"succeeded"},{"name":"b","status":"failed","error":"fail"}]}`, `"error":"fail"`},
		{"dva version", `{"value":9007199254740993}`, `9007199254740993`},
		{"dva ls", `{"error":{"exit_code":1,"message":"bad"}}`, `"message":"bad"`},
	} {
		got, err := marshalAgent(json.RawMessage(tc.raw), tc.cmd, 1)
		if err != nil || !json.Valid(got) || !strings.Contains(string(got), tc.want) {
			t.Errorf("%s: %s, %v", tc.cmd, got, err)
		}
	}
}
