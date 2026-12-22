package markdownview_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// The two published inputs, read only after their SHA-256 matches. The
// README beside them gives their provenance and licence.
const (
	conformanceDir = "testdata/conformance"
	commonMarkFile = "commonmark-0.31.2-spec.json"
	commonMarkHash = "d431b29d97b6f73e69d547109cf5081578fac931e72afe95639ebe766c1b2a20"
	commonMarkN    = 652
	gfmFile        = "gfm-0.29.html"
	gfmHash        = "b153d814fdfc8624bb6da7449162c1cd707a637f7d1c1b636eb44b9cf63fa220"
	gfmN           = 677
)

// conformanceExample is one numbered example. ID is "CM 12" or "GFM 12":
// the two specs number independently, and an input both share keeps both
// IDs.
type conformanceExample struct {
	ID       string
	Section  string
	Markdown string
	HTML     string
}

func conformanceID(spec string, n int) string { return spec + " " + strconv.Itoa(n) }

// loadConformance returns the CommonMark examples, then the GFM ones, each
// in published order. Every number from 1 to the published count appears
// exactly once.
func loadConformance() ([]conformanceExample, error) {
	data, err := conformanceRead(commonMarkFile, commonMarkHash)
	if err != nil {
		return nil, err
	}
	var cm []struct {
		Markdown, HTML, Section string
		Example                 int
	}
	if err := json.Unmarshal(data, &cm); err != nil {
		return nil, fmt.Errorf("%s: %w", commonMarkFile, err)
	}
	var out []conformanceExample
	for i, e := range cm {
		if e.Example != i+1 || e.Section == "" {
			return nil, fmt.Errorf("%s: entry %d is example %d in section %q", commonMarkFile, i+1, e.Example, e.Section)
		}
		out = append(out, conformanceExample{ID: conformanceID("CM", e.Example), Section: e.Section, Markdown: e.Markdown, HTML: e.HTML})
	}
	if len(cm) != commonMarkN {
		return nil, fmt.Errorf("%s has %d examples, expected %d", commonMarkFile, len(cm), commonMarkN)
	}
	data, err = conformanceRead(gfmFile, gfmHash)
	if err != nil {
		return nil, err
	}
	gfm, err := readGFM(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", gfmFile, err)
	}
	if len(gfm) != gfmN {
		return nil, fmt.Errorf("%s has %d examples, expected %d", gfmFile, len(gfm), gfmN)
	}
	return append(out, gfm...), nil
}

func conformanceRead(name, hash string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(conformanceDir, name))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != hash {
		return nil, fmt.Errorf("%s has SHA-256 %s, expected %s", name, got, hash)
	}
	return data, nil
}

// readGFM extracts every example of the published GFM page: the two code
// columns as text, with the page's → restored to the tab it stands for.
func readGFM(page string) ([]conformanceExample, error) {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return nil, err
	}
	var out []conformanceExample
	section := ""
	var walk func(*html.Node) error
	walk = func(n *html.Node) error {
		if n.Type == html.ElementNode && n.Data == "h2" {
			var title strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if htmlAttr(c, "class") != "number" {
					title.WriteString(htmlText(c))
				}
			}
			section = strings.Join(strings.Fields(title.String()), " ")
		}
		if n.Type == html.ElementNode && htmlAttr(n, "class") == "example" {
			id, ok := strings.CutPrefix(htmlAttr(n, "id"), "example-")
			number, err := strconv.Atoi(id)
			if !ok || err != nil {
				return fmt.Errorf("bad example id %q", htmlAttr(n, "id"))
			}
			if number != len(out)+1 || section == "" {
				return fmt.Errorf("example %d follows example %d in section %q", number, len(out), section)
			}
			fields := map[string]string{}
			var columns func(*html.Node) error
			columns = func(c *html.Node) error {
				class := htmlAttr(c, "class")
				if c.Type == html.ElementNode && c.Data == "code" && (class == "language-markdown" || class == "language-html") {
					if _, dup := fields[class]; dup {
						return fmt.Errorf("example %d repeats %s", number, class)
					}
					fields[class] = strings.ReplaceAll(htmlText(c), "→", "\t")
					return nil
				}
				for k := c.FirstChild; k != nil; k = k.NextSibling {
					if err := columns(k); err != nil {
						return err
					}
				}
				return nil
			}
			if err := columns(n); err != nil {
				return err
			}
			if len(fields) != 2 {
				return fmt.Errorf("example %d has %d code columns, expected two", number, len(fields))
			}
			out = append(out, conformanceExample{ID: conformanceID("GFM", number), Section: section, Markdown: fields["language-markdown"], HTML: fields["language-html"]})
			return nil
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return out, nil
}

func htmlAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func htmlText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(htmlText(c))
	}
	return b.String()
}
