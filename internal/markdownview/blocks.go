package markdownview

// Block state the parser carries from line to line besides an open fence
// (feat-markdown-tolerant-tables, plan section 3). Columns here are source
// columns: leading TABs expand to the next multiple of 4. They are kept apart
// from ListItem's offsets, which are bytes of the displayed line.

// indentCols is the column after line's leading spaces and TABs and the byte
// where its text starts.
func indentCols(line string) (col, at int) {
	for ; at < len(line) && (line[at] == ' ' || line[at] == '\t'); at++ {
		if line[at] == '\t' {
			col += 4 - col%4
		} else {
			col++
		}
	}
	return col, at
}
