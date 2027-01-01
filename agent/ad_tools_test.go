package agent

import (
	"strings"
	"testing"
)

func TestADToolInputValidation(t *testing.T) {
	cases := []struct {
		name string
		in   adToolInput
		want string
	}{
		{"missing dc", adToolInput{Domain: "corp.local"}, "dc is required"},
		{"missing domain", adToolInput{DC: "10.0.0.1"}, "domain is required"},
		{"oversize password", adToolInput{DC: "dc", Domain: "d", Password: strings.Repeat("x", 513)}, "credential exceeds"},
		{"bad timeout", adToolInput{DC: "dc", Domain: "d", TimeoutMS: -1}, "timeout_ms"},
		{"oversize dc", adToolInput{DC: strings.Repeat("x", 256), Domain: "d"}, "255 chars"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.validate("adcs_enum")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestADAuthArgs(t *testing.T) {
	// Anonymous: no args.
	argv, err := adAuthArgs(adToolInput{})
	if err != nil || argv != nil {
		t.Fatalf("anonymous = %v, %v", argv, err)
	}
	// Username+password.
	argv, err = adAuthArgs(adToolInput{Username: "svc", Domain: "corp.local", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(argv, " "), "svc@corp.local") || !strings.Contains(strings.Join(argv, " "), "pw") {
		t.Fatalf("auth argv wrong: %v", argv)
	}
	// Pass-the-hash.
	argv, err = adAuthArgs(adToolInput{Username: "svc", Domain: "d", Hash: "ntlmhash"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(argv, " "), "aad3b435b51404eeaad3b435b51404ee:ntlmhash") {
		t.Fatalf("hash argv wrong: %v", argv)
	}
	// Password+hash together refused.
	if _, err := adAuthArgs(adToolInput{Username: "u", Password: "p", Hash: "h"}); err == nil {
		t.Fatal("password+hash should be refused")
	}
	// Password without username refused.
	if _, err := adAuthArgs(adToolInput{Password: "p"}); err == nil {
		t.Fatal("password without username should be refused")
	}
}

func TestADGateBlocksWithoutPolicy(t *testing.T) {
	// No sandbox context in unit tests: the gate must fail closed.
	err := adGate(t.Context(), "adcs_enum", "dc.corp.local")
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("gate should refuse without task policy: %v", err)
	}
}

func TestADToolsRegistered(t *testing.T) {
	// The three tools build and carry the right names.
	ts := NewToolSet(nil, "worker")
	for name, tool := range map[string]interface{ Name() string }{
		"adcs_enum":         ts.adcsEnum(),
		"kerberos_roast":    ts.kerberosRoast(),
		"bloodhound_collect": ts.bloodhoundCollect(),
	} {
		if tool.Name() != name {
			t.Fatalf("tool name = %q, want %q", tool.Name(), name)
		}
	}
}
