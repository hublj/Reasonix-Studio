package config

import "strings"

// ReadCredential resolves one stored key for host-side tools that must call an
// endpoint without handing the secret to the model.
func ReadCredential(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	return processRoots().resolveCredentialForRootGlobalFirst(".", key).Value
}
