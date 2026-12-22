//go:build cmt_android

package main

import "os"

// androidCADirs are Android's CA stores, the preferred one first: the
// Conscrypt APEX store (Android 14+, updated by Mainline) and the system
// image's store.
var androidCADirs = []string{"/apex/com.android.conscrypt/cacerts", "/system/etc/security/cacerts"}

// androidCADir returns the CA directory the agent should hand Go on Android, or
// "" for none. The agent is a GOOS=linux build, and Go looks in Android's
// store only when built for GOOS=android: without this the system pool is
// empty on a phone and every TLS connection fails. The first of dirs that
// holds an entry is used, alone (a root the APEX store dropped must not come
// back from the older store). An SSL_CERT_FILE or SSL_CERT_DIR already set is
// the owner's choice and is kept.
func androidCADir(getenv func(string) string, dirs []string) string {
	if getenv("SSL_CERT_FILE") != "" || getenv("SSL_CERT_DIR") != "" {
		return ""
	}
	for _, d := range dirs {
		if ents, err := os.ReadDir(d); err == nil && len(ents) > 0 {
			return d
		}
	}
	return ""
}
