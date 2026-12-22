package markdownview

import "strings"

// ChoicesInfo is the info string of a quick-reply fence.
const ChoicesInfo = "choices"

// Choices is a message's quick-reply question: a closed top-level
// ```choices fence that is the message's last block. Its first nonblank line
// is the prompt; each further nonblank line is one "- label". The Markdown
// stays ordinary text for any other renderer; the feature showing it decides
// where an answer goes.
type Choices struct {
	Prompt string
	Labels []string
	// Context is the Markdown before the question, as Plain(text) holds it,
	// without trailing blank space: what is shown, selected and quoted above
	// the question. It is a prefix of Plain(text).
	Context    string
	References *ReferenceContext // definitions from the whole message
}

// ParseChoices recognizes text's quick-reply question with the same parser
// that renders it. Anything else, including a second unquoted choices fence, one
// followed by any visible block, unclosed, quoted, inside a list item, or
// holding a line that is not a "- label", is ordinary Markdown.
func ParseChoices(text string) (Choices, bool) {
	return ParseChoicesWithPolicy(text, nil, nil)
}

// ParseChoicesWithPolicy decides visibility using the same link and picture
// admissions as the view that will draw the question.
func ParseChoicesWithPolicy(text string, links LinkPolicy, images ImagePolicy) (Choices, bool) {
	if !strings.Contains(text, ChoicesInfo) {
		return Choices{}, false
	}
	plain := Plain(text)
	doc := Parse(text, ParseOptions{MapSource: true, Links: links, Images: images})
	lines := doc.Lines
	if len(doc.Sources) != len(lines) {
		return Choices{}, false
	}
	last := len(lines) - 1
	for last >= 0 && (lines[last].Hidden || !lines[last].Decor && lines[last].Fence == FenceNone && strings.TrimSpace(lines[last].Text) == "") {
		last--
	}
	if last < 0 || lines[last].Fence != FenceClose {
		return Choices{}, false
	}
	opener := -1
	for i := last - 1; i >= 0; i-- {
		if lines[i].Fence == FenceOpen {
			opener = i
			break
		}
	}
	if opener < 0 || lines[opener].Text != ChoicesInfo || lines[opener].Nested {
		return Choices{}, false
	}
	for i := range lines {
		if i != opener && lines[i].Fence == FenceOpen && !lines[i].Quote && lines[i].Text == ChoicesInfo {
			return Choices{}, false
		}
	}
	start := doc.Sources[opener].Start
	if start < 0 || start > len(plain) {
		return Choices{}, false
	}
	c := Choices{Context: strings.TrimRight(plain[:start], " \t\n")}
	for _, line := range strings.Split(lines[opener].Block, "\n") {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if c.Prompt == "" {
			c.Prompt = strings.TrimSpace(line)
			continue
		}
		label, ok := strings.CutPrefix(strings.TrimLeft(line, " "), "- ")
		if !ok || strings.TrimSpace(label) == "" {
			return Choices{}, false
		}
		c.Labels = append(c.Labels, strings.TrimSpace(label))
	}
	if c.Prompt == "" {
		return Choices{}, false
	}
	var hidden []int
	for _, source := range doc.Sources {
		if source.HiddenDefinition {
			hidden = append(hidden, source.Start)
		}
	}
	c.References = ReadReferences(plain, hidden)
	return c, true
}
