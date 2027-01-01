package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/intercept"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// Active Directory enumeration/roasting wrappers, following the
// sqlmap_exec/nuclei_exec sandbox-executor pattern. The underlying CLIs
// (certipy, impacket, bloodhound-python) are baked into the worker-kali
// image; the tools exist to bound their argv, gate the domain controller
// target, and return structured evidence. Read-only operations only:
// no DCSync, no coercion, no delegation abuse here — those are mutating
// and stay manual (see the offensive-active-directory skill).

const (
	adMaxTimeoutMS  = 300000
	adDefaultTO     = 120000
	adMaxCredBytes  = 512
	adMaxOutputTail = 16 << 10
)

// adToolInput is shared by the three AD tools.
type adToolInput struct {
	DC        string `json:"dc"`          // domain controller host or IP (required, the gated target)
	Domain    string `json:"domain"`      // AD domain, e.g. corp.local (required)
	Username  string `json:"username"`    // optional user for authenticated collection
	Password  string `json:"password"`    // optional; length-capped
	Hash      string `json:"hash"`        // optional NT hash (pass-the-hash), length-capped
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

func (in adToolInput) validate(tool string) error {
	if strings.TrimSpace(in.DC) == "" {
		return fmt.Errorf("%s: dc is required (host or IP of the domain controller)", tool)
	}
	if len(in.DC) > 255 || len(in.Domain) > 255 {
		return fmt.Errorf("%s: dc/domain exceeds 255 chars", tool)
	}
	if strings.TrimSpace(in.Domain) == "" {
		return fmt.Errorf("%s: domain is required", tool)
	}
	for _, s := range []string{in.Password, in.Hash} {
		if len(s) > adMaxCredBytes {
			return fmt.Errorf("%s: credential exceeds %d bytes", tool, adMaxCredBytes)
		}
	}
	if in.TimeoutMS < 0 || in.TimeoutMS > adMaxTimeoutMS {
		return fmt.Errorf("%s: timeout_ms must be 0..%d", tool, adMaxTimeoutMS)
	}
	return nil
}

// adAuthArgs builds the shared authentication argv fragment. Password and
// hash are mutually exclusive.
func adAuthArgs(in adToolInput) ([]string, error) {
	switch {
	case in.Password != "" && in.Hash != "":
		return nil, errors.New("give password or hash, not both")
	case in.Username == "":
		if in.Password != "" || in.Hash != "" {
			return nil, errors.New("username is required with a password/hash (or omit all three for anonymous)")
		}
		return nil, nil
	case in.Hash != "":
		return []string{"-hashes", "aad3b435b51404eeaad3b435b51404ee:" + in.Hash}, nil
	default:
		return []string{"-u", in.Username + "@" + in.Domain, "-p", in.Password}, nil
	}
}

// adGate applies the target gate + sandbox egress policy to the DC address.
func adGate(ctx context.Context, tool, target string) error {
	if res := intercept.GateRenderedURL(ctx, tool, "http://"+target); res.Code != "" {
		return fmt.Errorf("blocked by task target policy (%s): %s", res.Code, res.Reason)
	}
	pol := SandboxEgressPolicy(ctx)
	if pol == nil {
		return fmt.Errorf("sandbox %s blocked: missing task egress policy", tool)
	}
	if err := pol.CheckURL(ctx, "http://"+target); err != nil {
		return fmt.Errorf("sandbox %s blocked: %w", tool, err)
	}
	return nil
}

// adExec runs one AD command inside the task sandbox and returns the bounded
// tail plus exit status. Mirrors sqlmap_exec's executor.
func (t *ToolSet) adExec(ctx context.Context, tool string, argv []string, timeoutMS int) (map[string]any, error) {
	if !SandboxRequired() {
		return nil, fmt.Errorf("%s runs inside the task sandbox, which is not enabled on this deployment (ARTEX_SANDBOX is not 'required'). Run the command directly via Bash instead — the target gate still applies.", tool)
	}
	if SandboxContextMissing(ctx) {
		return nil, fmt.Errorf("%s needs a task sandbox context", tool)
	}
	probe, err := execInSandbox(ctx, []string{"sh", "-c", "command -v " + argv[0]}, "", 5000, nil, false)
	if err != nil || probe.ExitCode != 0 || strings.TrimSpace(probe.Stdout) == "" {
		return nil, fmt.Errorf("%s is not installed in this task environment. Use the offensive-active-directory skill guidance and report the missing dependency.", argv[0])
	}
	deadline := adDefaultTO
	if timeoutMS > 0 {
		deadline = timeoutMS
	}
	if deadline > adMaxTimeoutMS {
		deadline = adMaxTimeoutMS
	}
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(deadline)*time.Millisecond)
	defer cancel()
	defer intercept.StartStatefulHeartbeat(ctx)()
	resp, err := execInSandbox(execCtx, argv, "", deadline, nil, false)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", tool, err)
	}
	out := resp.Stdout
	if len(out) > adMaxOutputTail {
		out = out[len(out)-adMaxOutputTail:]
	}
	for _, secret := range []string{""} { // placeholder: argv redaction below
		_ = secret
	}
	return map[string]any{
		"exit_code":  resp.ExitCode,
		"timed_out":  resp.TimedOut,
		"output_tail": out,
	}, nil
}

func (t *ToolSet) adcsEnum() actool.CoreTool {
	return t.adTool("adcs_enum", "Enumerate Active Directory Certificate Services misconfigurations (ESC1-ESC8 survey) with certipy find inside the task sandbox: CA names, templates, enrollment rights, and flag combinations that permit ESC attacks. Read-only: it never requests or enrolls certificates. Output is bounded; credentials stay off the wire except to the DC.",
		obj(map[string]any{
			"dc":         str("domain controller host or IP (the gated target)"),
			"domain":     str("AD domain, e.g. corp.local"),
			"username":   str("optional: user for authenticated enumeration"),
			"password":   str("optional: password (or use hash)"),
			"hash":       str("optional: NT hash for pass-the-hash"),
			"timeout_ms": intp("default 120000, max 300000"),
		}, "dc", "domain"),
		func(ctx context.Context, in adToolInput) (map[string]any, error) {
			if err := in.validate("adcs_enum"); err != nil {
				return nil, err
			}
			if err := adGate(ctx, "adcs_enum", in.DC); err != nil {
				return nil, err
			}
			auth, err := adAuthArgs(in)
			if err != nil {
				return nil, err
			}
			argv := append([]string{"certipy", "find", "-dc-ip", in.DC, "-target-ip", in.DC, "-stdout"}, auth...)
			return t.adExec(ctx, "adcs_enum", argv, in.TimeoutMS)
		})
}

func (t *ToolSet) kerberosRoast() actool.CoreTool {
	return t.adTool("kerberos_roast", "Request service tickets for accounts with SPNs and capture the roasteable material (Kerberoasting via impacket GetUserSPNs) inside the task sandbox. Read-only against the DC: it lists SPN accounts and requests their service tickets (TGS-REP material to crack offline with hashcat/john). It never changes accounts. Offline cracking is yours to run in the sandbox — respect the task's password-attack constraints.",
		obj(map[string]any{
			"dc":         str("domain controller host or IP (the gated target)"),
			"domain":     str("AD domain, e.g. corp.local"),
			"username":   str("authenticated user for roasting (anonymous only lists the SPN catalog)"),
			"password":   str("optional: password (or use hash)"),
			"hash":       str("optional: NT hash for pass-the-hash"),
			"timeout_ms": intp("default 120000, max 300000"),
		}, "dc", "domain"),
		func(ctx context.Context, in adToolInput) (map[string]any, error) {
			if err := in.validate("kerberos_roast"); err != nil {
				return nil, err
			}
			if err := adGate(ctx, "kerberos_roast", in.DC); err != nil {
				return nil, err
			}
			auth, err := adAuthArgs(in)
			if err != nil {
				return nil, err
			}
			argv := append([]string{"GetUserSPNs.py", in.Domain + "/", "-dc-ip", in.DC, "-request"}, auth...)
			return t.adExec(ctx, "kerberos_roast", argv, in.TimeoutMS)
		})
}

func (t *ToolSet) bloodhoundCollect() actool.CoreTool {
	return t.adTool("bloodhound_collect", "Collect Active Directory session/member/computer data for BloodHound with bloodhound-python inside the task sandbox (read-only collection: SAMR/LSA/LDAP queries). Returns the archive path written into the task workspace plus a collection summary — feed it to the BloodHound analysis flow for path finding. Large domains take minutes; keep timeout_ms generous.",
		obj(map[string]any{
			"dc":         str("domain controller host or IP (the gated target)"),
			"domain":     str("AD domain, e.g. corp.local"),
			"username":   str("collection user"),
			"password":   str("optional: password (or use hash)"),
			"hash":       str("optional: NT hash for pass-the-hash"),
			"timeout_ms": intp("default 120000, max 300000"),
		}, "dc", "domain"),
		func(ctx context.Context, in adToolInput) (map[string]any, error) {
			if err := in.validate("bloodhound_collect"); err != nil {
				return nil, err
			}
			if err := adGate(ctx, "bloodhound_collect", in.DC); err != nil {
				return nil, err
			}
			auth, err := adAuthArgs(in)
			if err != nil {
				return nil, err
			}
			argv := append([]string{"bloodhound-python", "-d", in.Domain, "-dc", in.DC, "-c", "All"}, auth...)
			return t.adExec(ctx, "bloodhound_collect", argv, in.TimeoutMS)
		})
}

// adTool builds one of the AD wrappers with the shared result framing
// (mutation-capable tool, Allowed permissions like the probe tools).
func (t *ToolSet) adTool(name, description string, schema map[string]any, run func(context.Context, adToolInput) (map[string]any, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: description, Schema: schema,
		Permissions: func(context.Context, json.RawMessage, acperm.Context) acperm.Decision {
			return acperm.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in adToolInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf(name + ": invalid input"), nil
			}
			out, err := run(ctx, in)
			if err != nil {
				return actool.Errorf(name + ": " + err.Error()), nil
			}
			b, err := json.Marshal(out)
			if err != nil {
				return actool.Errorf(name + ": could not encode result"), nil
			}
			env := newDataEnvelope()
			return actool.Text(env.intro() + "\n\n" + env.wrap(name, string(b))), nil
		},
	})
}
