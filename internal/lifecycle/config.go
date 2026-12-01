package lifecycle

// The [core] table of $XDG_CONFIG_HOME/muse-for-linux/config.toml is the third
// place an explicit developer override may be written (--core is the first).
// Both are explicit; neither is a fallback, and neither is consulted when the
// other is set.
//
// This reads one table and one key. It is deliberately not a TOML parser: the
// app needs no general one yet, and a hand-written reader that only understands
// "path = ..." inside "[core]" cannot silently accept a config the rest of the
// app disagrees about.

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// ConfigCorePath returns the [core] path from path, or "" when the file or the
// key is absent. A file that exists but cannot be read, or a [core] path that is
// not a string, is an error: silently ignoring a broken config is how a
// developer spends an hour on the wrong core.
func ConfigCorePath(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read %s: %v", path, err)
	}
	defer file.Close()

	inCore := false
	scanner := bufio.NewScanner(file)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if strings.HasPrefix(text, "[") {
			inCore = text == "[core]"
			continue
		}
		if !inCore {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok || strings.TrimSpace(key) != "path" {
			continue
		}
		value = strings.TrimSpace(value)
		if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		value = strings.Trim(value, `"`)
		if value == "" {
			return "", fmt.Errorf("%s:%d: [core] path is empty", path, line)
		}
		return value, nil
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("cannot read %s: %v", path, err)
	}
	return "", nil
}
