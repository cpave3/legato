package obsidianmd

import "bytes"

// hideComments hides %%…%% comments (Obsidian Help › Basic formatting
// syntax: Comments), pairing each %% with the next. A %% with none after it
// is plain text and hides nothing.
func hideComments(textOf []byte) []span {
	var removed []span
	for i := 0; i+1 < len(textOf); {
		open := bytes.Index(textOf[i:], []byte("%%"))
		if open < 0 {
			break
		}
		open += i
		closing := bytes.Index(textOf[open+2:], []byte("%%"))
		if closing < 0 {
			break
		}
		end := open + 2 + closing + 2
		fill(textOf[open:end], hidden)
		removed = append(removed, span{open, end})
		i = end
	}
	return removed
}

// hideMath hides math (Obsidian Help › Advanced formatting syntax: Math),
// read as Obsidian's pandoc rules read it: $$…$$ blocks, and $…$ on one
// line where the opening $ is not followed by a space and the closing $ is
// not preceded by a space nor followed by a digit. So "costs $5 and $10"
// holds no math. An unclosed $$ is plain text.
func hideMath(textOf []byte) []span {
	var removed []span
	for i := 0; i < len(textOf); i++ {
		switch {
		case textOf[i] == '\\':
			i++
		case textOf[i] != '$':
		case i+1 < len(textOf) && textOf[i+1] == '$':
			closing := bytes.Index(textOf[i+2:], []byte("$$"))
			if closing < 0 {
				i++
				continue
			}
			end := i + 2 + closing + 2
			fill(textOf[i:end], hidden)
			removed = append(removed, span{i, end})
			i = end - 1
		default:
			if end, ok := inlineMath(textOf, i); ok {
				fill(textOf[i:end], hidden)
				removed = append(removed, span{i, end})
				i = end - 1
			}
		}
	}
	return removed
}

// inlineMath finds the end of $…$ math opened at open.
func inlineMath(textOf []byte, open int) (int, bool) {
	if open+1 >= len(textOf) || isBlank(textOf[open+1]) {
		return 0, false
	}
	for j := open + 1; j < len(textOf); j++ {
		switch textOf[j] {
		case '\n':
			return 0, false
		case '\\':
			j++
		case '$':
			if isBlank(textOf[j-1]) {
				continue
			}
			if j+1 < len(textOf) && textOf[j+1] >= '0' && textOf[j+1] <= '9' {
				continue
			}
			return j + 1, true
		}
	}
	return 0, false
}

func isBlank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == hidden || c == outside
}
