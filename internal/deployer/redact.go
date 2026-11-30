package deployer

import (
	"regexp"
	"strings"
)

var (
	pemKeyRegex = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	bearerRegex = regexp.MustCompile(`(?i)(Authorization:\s*Bearer\s+|Bearer\s+)[A-Za-z0-9._\-+=]{8,}`)
	pveTokenRegex = regexp.MustCompile(`(?i)(PVEAPIToken=)[^\s;"']+`)
	urlCredRegex  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)([^/\s:@]+):([^/\s@]+)@`)
	kvSecretRegex = regexp.MustCompile(`(?i)(password|passwd|api_token|ssh_private_key|private_key|secret|token)(\s*[:=]\s*|\s*["']\s*:\s*)("[^"]*"|'[^']*'|[^\s,;&}]+)`)
)

// ScrubSensitiveText removes PEM private keys, Bearer/PVE tokens, inline URL credentials,
// and key-value/JSON password or secret fields before emitting logs or SSE events.
func ScrubSensitiveText(input string) string {
	if input == "" {
		return ""
	}
	out := pemKeyRegex.ReplaceAllString(input, RedactedPlaceholder)
	out = bearerRegex.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = pveTokenRegex.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = urlCredRegex.ReplaceAllString(out, "${1}${2}:"+RedactedPlaceholder+"@")
	out = kvSecretRegex.ReplaceAllStringFunc(out, func(m string) string {
		subs := kvSecretRegex.FindStringSubmatch(m)
		if len(subs) < 4 {
			return m
		}
		val := subs[3]
		if strings.HasPrefix(val, `"`) && strings.HasSuffix(val, `"`) {
			return subs[1] + subs[2] + `"` + RedactedPlaceholder + `"`
		}
		if strings.HasPrefix(val, `'`) && strings.HasSuffix(val, `'`) {
			return subs[1] + subs[2] + `'` + RedactedPlaceholder + `'`
		}
		return subs[1] + subs[2] + RedactedPlaceholder
	})
	return out
}
