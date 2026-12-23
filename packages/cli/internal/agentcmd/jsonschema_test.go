package agentcmd

import (
	"strings"
	"testing"
)

func TestValidateInstanceMinimalSchema(t *testing.T) {
	schema := `{
	  "type":"object",
	  "required":["name","scores"],
	  "additionalProperties":false,
	  "properties":{
	    "name":{"type":"string","minLength":1,"maxLength":5},
	    "scores":{"type":"array","items":{"type":"integer","minimum":0,"maximum":10}},
	    "kind":{"enum":["a","b"]},
	    "flag":{"type":["boolean","null"]}
	  }
	}`
	ok := `{"name":"abc","scores":[0,10,5],"kind":"a","flag":null}`
	if err := validateInstance([]byte(schema), ok); err != nil {
		t.Fatalf("valid instance rejected: %v", err)
	}
	bad := []string{
		`not json`,
		`{"name":"abc"}`,
		`{"name":"abcdef","scores":[]}`,
		`{"name":"abc","scores":[11]}`,
		`{"name":"abc","scores":[1.5]}`,
		`{"name":"abc","scores":[],"kind":"c"}`,
		`{"name":"abc","scores":[],"flag":"yes"}`,
		`{"name":"abc","scores":[],"extra":1}`,
		`{"name":"abc","scores":[]} trailing`,
	}
	for _, b := range bad {
		if err := validateInstance([]byte(schema), b); err == nil {
			t.Errorf("expected rejection for %s", b)
		}
	}
	if err := validateSchemaDefinition([]byte(`{"type":"object"}`)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`[]`, `{"type": 1}`, `{bad`} {
		if err := validateSchemaDefinition([]byte(s)); err == nil || !strings.Contains(err.Error(), "") {
			t.Errorf("expected schema error for %s", s)
		}
	}
}
