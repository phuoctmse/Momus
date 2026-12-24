package compare

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// Split breaks a command into arguments without using a shell, so probes work
// on images that have none. Single and double quotes and backslashes work.
func Split(s string) ([]string, error) {
	var out []string
	var b strings.Builder
	var quote rune
	open, esc := false, false
	for _, r := range s {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, open = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if open {
				out = append(out, b.String())
				b.Reset()
				open = false
			}
		default:
			b.WriteRune(r)
			open = true
		}
	}
	if quote != 0 || esc {
		return nil, errors.New("unfinished quote or escape")
	}
	if open {
		out = append(out, b.String())
	}
	return out, nil
}

// CheckVolume accepts only a path inside the container. Host folders and named
// volumes are refused: the new image could change or destroy real data.
func CheckVolume(p string) error {
	if strings.Contains(p, ":") {
		return fmt.Errorf("-v %s: give only the path inside the container; momus never mounts host folders or existing volumes, it uses temporary ones", p)
	}
	if !path.IsAbs(p) || path.Clean(p) == "/" {
		return fmt.Errorf("-v %s: must be an absolute path inside the container, such as /data", p)
	}
	return nil
}
