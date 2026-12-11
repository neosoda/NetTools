package api

import (
	"regexp"
	"strings"
)

var secretLineRe = regexp.MustCompile(`(?i)\b(password|passwd|secret|community|private-key|authentication-key|privacy-password|psk|key-string|pre-shared-key|auth-key|priv-key|enable secret)\b`)

// RedactText masks the remainder of every line mentioning a secret
// (passwords, SNMP communities, keys) in device configurations and outputs.
func RedactText(content string) string {
	if !secretLineRe.MatchString(content) {
		return content
	}
	lines := strings.Split(content, "\n")
	for i, l := range lines {
		if idx := secretLineRe.FindStringIndex(l); idx != nil {
			lines[i] = l[:idx[1]] + " <masqué par NetTools>"
		}
	}
	return strings.Join(lines, "\n")
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[@-Z\\-_]`)

// CleanOutput removes terminal escape sequences and control characters from
// device output (kept: newline and tab). Device output is untrusted data.
func CleanOutput(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r == '\r' || r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '‮' || r == '‭' || r == '⁦' || r == '⁧' || r == '⁨' || r == '⁩' {
			return -1
		}
		return r
	}, s)
}

// RedactData masks secrets in every string of a JSON-like value (events).
func RedactData(v any) any {
	switch t := v.(type) {
	case string:
		return RedactText(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = RedactData(val)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(t))
		for k, val := range t {
			out[k] = RedactText(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = RedactData(val)
		}
		return out
	}
	return v
}
