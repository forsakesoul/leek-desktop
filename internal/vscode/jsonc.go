package vscode

// plain turns JSON with comments and trailing commas, as VS Code writes its
// settings, into JSON. Strings are left as they are.
func plain(b []byte) []byte {
	out := make([]byte, 0, len(b))
	comma := -1 // where in out a comma waits to see what follows
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '"':
			start := i
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
			out, comma = append(out, b[start:min(i+1, len(b))]...), -1
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i+1 < len(b) && b[i+1] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			for i += 2; i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/'); i++ {
			}
			i++
			out = append(out, ' ')
		case c == ',':
			comma = len(out)
			out = append(out, c)
		case c == '}' || c == ']':
			if comma >= 0 {
				out[comma] = ' '
			}
			out, comma = append(out, c), -1
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			out = append(out, c)
		default:
			out, comma = append(out, c), -1
		}
	}
	return out
}
