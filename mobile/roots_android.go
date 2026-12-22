package mobile

import "os"

// Depuis Android 14, les autorités du système sont mises à jour dans un
// module, que crypto/x509 ne connaît pas : il lit /system, figé à la version
// d'Android de l'appareil. SSL_CERT_DIR, lu à la première vérification, lui
// donne le bon répertoire. Les autorités ajoutées par l'utilisateur ne sont
// pas suivies, comme dans toute application depuis Android 7.
func init() {
	if os.Getenv("SSL_CERT_DIR") != "" {
		return
	}
	for _, dir := range []string{"/apex/com.android.conscrypt/cacerts", "/system/etc/security/cacerts"} {
		if l, err := os.ReadDir(dir); err == nil && len(l) > 0 {
			os.Setenv("SSL_CERT_DIR", dir)
			return
		}
	}
}
