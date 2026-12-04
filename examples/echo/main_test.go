// Tests of the echo bot's Handler.

package main

import (
	"context"
	"encoding/json"
	"testing"

	botkit "github.com/diagramtale/botropolis-botkit"
)

// TestTheEchoBotLetsInOnlyThoseWhoGaveAName judges three gatherings.
func TestTheEchoBotLetsInOnlyThoseWhoGaveAName(test *testing.T) {
	var cases map[string]bool = map[string]bool{`{"name":"Ada"}`: true, `{"name":" "}`: false, `not json`: false}
	var gathered string
	var want bool
	for gathered, want = range cases {
		var verdict botkit.Verdict
		var err error
		if verdict, err = (echo{}).Validate(context.Background(), "a", json.RawMessage(gathered)); err != nil {
			test.Fatal(err)
		}
		if verdict.Pass != want {
			test.Errorf("%s: %v", gathered, verdict.Pass)
		}
	}
}
