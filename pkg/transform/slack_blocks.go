package transform

import (
	"crypto/rand"
	"strings"
	"unicode/utf16"

	extast "github.com/yuin/goldmark/extension/ast"
)

const (
	slackTableMaxRows       = 100
	slackTableMaxColumns    = 20
	slackTableMaxCharacters = 10000
)

type slackTable struct {
	start int
	end   int
	block map[string]any
}

func (r *slackRenderer) tableBlock(table *extast.Table) (map[string]any, bool) {
	var rows [][]any
	columns, characters := 0, 0
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		_, isHeader := row.(*extast.TableHeader)
		var cells []any
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			var cellAttrs map[string]any
			if isHeader {
				cellAttrs = map[string]any{"bold": true}
			}
			scratch := &slackRenderer{source: r.source}
			scratch.renderInlineChildren(cell, cellAttrs, nil, 0)
			elements := slackInlineElements(scratch.ops)
			for _, op := range scratch.ops {
				characters += len(utf16.Encode([]rune(op.Insert)))
			}
			cells = append(cells, slackTableCell(elements))
		}
		columns = max(columns, len(cells))
		rows = append(rows, cells)
	}
	if len(rows) == 0 || len(rows) > slackTableMaxRows || columns > slackTableMaxColumns || characters > slackTableMaxCharacters {
		return nil, false
	}
	for i := range rows {
		for len(rows[i]) < columns {
			rows[i] = append(rows[i], nil)
		}
	}
	return map[string]any{"type": "table", "block_id": slackBlockID(), "rows": rows}, true
}

func slackTableCell(elements []map[string]any) any {
	switch {
	case len(elements) == 0:
		return nil
	case len(elements) == 1 && elements[0]["type"] == "text" && elements[0]["style"] == nil:
		return map[string]any{"type": "raw_text", "text": elements[0]["text"]}
	default:
		return map[string]any{"type": "rich_text", "elements": []map[string]any{{"type": "rich_text_section", "elements": elements}}}
	}
}

func (r *slackRenderer) blockKit() []any {
	var blocks []any
	if before := slackRichTextElements(r.ops[:r.table.start]); len(before) > 0 {
		blocks = append(blocks, slackRichText(before...))
	}
	blocks = append(blocks, r.table.block)
	if after := slackRichTextElements(r.ops[r.table.end:]); len(after) > 0 {
		blocks = append(blocks, slackRichText(after...))
	}
	return blocks
}

func slackRichText(elements ...map[string]any) map[string]any {
	return map[string]any{"type": "rich_text", "block_id": slackBlockID(), "elements": elements}
}

func slackBlockID() string {
	return rand.Text()[:5]
}

type slackLine struct {
	inserts []slackOp
	attrs   map[string]any
}

func (l slackLine) kind() string {
	switch {
	case l.attrs["code-block"] == true:
		return "code"
	case l.attrs["list"] != nil:
		return "list"
	case l.attrs["blockquote"] == true:
		return "quote"
	default:
		return "text"
	}
}

func (l slackLine) blank() bool {
	return len(l.inserts) == 0 && l.kind() == "text"
}

func (l slackLine) border() int {
	if l.attrs["blockquote"] == true {
		return 1
	}
	return 0
}

func splitSlackLines(ops []slackOp) []slackLine {
	var lines []slackLine
	var current []slackOp
	for _, op := range ops {
		if op.Insert == "\n" {
			lines = append(lines, slackLine{inserts: current, attrs: op.Attributes})
			current = nil
			continue
		}
		parts := strings.Split(op.Insert, "\n")
		for i, part := range parts {
			if i > 0 {
				lines = append(lines, slackLine{inserts: current})
				current = nil
			}
			if part != "" {
				current = append(current, slackOp{Insert: part, Attributes: op.Attributes})
			}
		}
	}
	if len(current) > 0 {
		lines = append(lines, slackLine{inserts: current})
	}
	return lines
}

func slackRichTextElements(ops []slackOp) []map[string]any {
	lines := splitSlackLines(ops)
	for len(lines) > 0 && lines[0].blank() {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1].blank() {
		lines = lines[:len(lines)-1]
	}

	var elements []map[string]any
	for i := 0; i < len(lines); {
		kind, border := lines[i].kind(), lines[i].border()
		j := i + 1
		for j < len(lines) && lines[j].kind() == kind && lines[j].border() == border {
			j++
		}
		group := lines[i:j]
		switch kind {
		case "code":
			elements = append(elements, slackPreformatted(group, border))
		case "list":
			elements = append(elements, slackLists(group, border)...)
		case "quote":
			if quoted := slackJoinLines(group, false); len(quoted) > 0 {
				elements = append(elements, map[string]any{"type": "rich_text_quote", "elements": quoted})
			}
		default:
			elements = append(elements, map[string]any{"type": "rich_text_section", "elements": slackJoinLines(group, true)})
		}
		i = j
	}
	return elements
}

func slackJoinLines(lines []slackLine, terminateLast bool) []map[string]any {
	var ops []slackOp
	for i, line := range lines {
		ops = append(ops, line.inserts...)
		if i < len(lines)-1 || terminateLast {
			ops = append(ops, slackOp{Insert: "\n"})
		}
	}
	return slackInlineElements(ops)
}

func slackPreformatted(lines []slackLine, border int) map[string]any {
	texts := make([]string, len(lines))
	for i, line := range lines {
		for _, op := range line.inserts {
			texts[i] += op.Insert
		}
	}
	element := map[string]any{
		"type":     "rich_text_preformatted",
		"elements": []map[string]any{{"type": "text", "text": strings.Join(texts, "\n")}},
	}
	if border > 0 {
		element["border"] = border
	}
	return element
}

func slackLists(lines []slackLine, border int) []map[string]any {
	var lists []map[string]any
	numbered := map[int]int{}
	var current map[string]any
	var currentStyle string
	currentIndent := -1
	for _, line := range lines {
		style := "bullet"
		if line.attrs["list"] == "ordered" {
			style = "ordered"
		}
		indent, _ := line.attrs["indent"].(int)
		for depth := range numbered {
			if depth > indent {
				delete(numbered, depth)
			}
		}
		if current == nil || style != currentStyle || indent != currentIndent {
			current = map[string]any{"type": "rich_text_list", "style": style, "indent": indent, "elements": []map[string]any{}}
			if style == "ordered" && numbered[indent] > 0 {
				current["offset"] = numbered[indent]
			}
			if border > 0 {
				current["border"] = border
			}
			lists = append(lists, current)
			currentStyle, currentIndent = style, indent
		}
		if style == "ordered" {
			numbered[indent]++
		} else {
			delete(numbered, indent)
		}
		current["elements"] = append(current["elements"].([]map[string]any), map[string]any{
			"type":     "rich_text_section",
			"elements": slackInlineElements(line.inserts),
		})
	}
	return lists
}

func slackInlineElements(ops []slackOp) []map[string]any {
	var elements []map[string]any
	var lastKey string
	for _, op := range ops {
		if op.Insert == "" {
			continue
		}
		style := map[string]any{}
		for _, key := range []string{"bold", "italic", "strike", "code"} {
			if op.Attributes[key] == true {
				style[key] = true
			}
		}
		element := map[string]any{"type": "text", "text": op.Insert}
		key := "text"
		if url, ok := op.Attributes["link"].(string); ok {
			element = map[string]any{"type": "link", "url": url, "text": op.Insert}
			key = "link " + url
		}
		if len(style) > 0 {
			element["style"] = style
			for _, name := range []string{"bold", "italic", "strike", "code"} {
				if style[name] == true {
					key += " " + name
				}
			}
		}
		if len(elements) > 0 && key == lastKey {
			last := elements[len(elements)-1]
			last["text"] = last["text"].(string) + op.Insert
			continue
		}
		elements = append(elements, element)
		lastKey = key
	}
	return elements
}
