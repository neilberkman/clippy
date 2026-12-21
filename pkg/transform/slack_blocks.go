package transform

import (
	"crypto/rand"
	"fmt"
	"strings"
	"unicode/utf16"

	extast "github.com/yuin/goldmark/extension/ast"
)

const (
	slackTableMaxRows       = 100
	slackTableMaxColumns    = 20
	slackTableMaxCharacters = 10000
)

const (
	slackTableInList    = "in_list"
	slackTableInQuote   = "in_quote"
	slackTableOverLimit = "over_limit"
)

type slackTable struct {
	start            int
	end              int
	block            map[string]any
	rows             int
	columns          int
	characters       int
	charactersBefore int
	inList           bool
	inQuote          bool
	native           bool
}

func (r *slackRenderer) measureTable(table *extast.Table) slackTable {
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
	for i := range rows {
		for len(rows[i]) < columns {
			rows[i] = append(rows[i], nil)
		}
	}
	return slackTable{
		block:      map[string]any{"type": "table", "block_id": slackBlockID(), "rows": rows},
		rows:       len(rows),
		columns:    columns,
		characters: characters,
	}
}

func (t slackTable) withinSizeLimits() bool {
	return t.rows <= slackTableMaxRows && t.columns <= slackTableMaxColumns && t.characters <= slackTableMaxCharacters
}

func slackTableName(number, total int) string {
	if total == 1 {
		return "The table"
	}
	return fmt.Sprintf("Table %d of %d", number, total)
}

func (t slackTable) flattenedWarning(number, total int) SlackWarning {
	var reason string
	var problems, fixes []string
	add := func(code, problem, fix string) {
		if reason == "" {
			reason = code
		}
		problems = append(problems, problem)
		fixes = append(fixes, fix)
	}
	if t.rows > slackTableMaxRows {
		add(slackTableOverLimit, fmt.Sprintf("it has %d rows, and a Slack table holds at most %d", t.rows, slackTableMaxRows), fmt.Sprintf("split it into tables of at most %d rows", slackTableMaxRows))
	}
	if t.columns > slackTableMaxColumns {
		add(slackTableOverLimit, fmt.Sprintf("it has %d columns, and a Slack table holds at most %d", t.columns, slackTableMaxColumns), fmt.Sprintf("cut it to at most %d columns", slackTableMaxColumns))
	}
	if t.characters > slackTableMaxCharacters {
		add(slackTableOverLimit, fmt.Sprintf("its cells hold %d characters of text, and Slack allows %d across all tables in a message", t.characters, slackTableMaxCharacters), "split it across messages or shorten its cells")
	}
	switch {
	case t.inList:
		add(slackTableInList, "it is inside a list, and Slack places tables only outside lists and quotes", "move it out of the list")
	case t.inQuote:
		add(slackTableInQuote, "it is inside a quote, and Slack places tables only outside lists and quotes", "move it out of the quote")
	}
	if reason == "" {
		add(slackTableOverLimit, fmt.Sprintf("its %d characters of cell text would bring this message's native tables to %d, and Slack allows %d across all tables in a message", t.characters, t.charactersBefore+t.characters, slackTableMaxCharacters), "copy it as a separate message, or move some of its contents into prose")
	}
	return SlackWarning{
		Code:    "table_flattened",
		Message: fmt.Sprintf("%s became text rows separated by pipes: %s. To make it a native table, %s.", slackTableName(number, total), strings.Join(problems, "; "), strings.Join(fixes, " and ")),
		Table:   number,
		Reason:  reason,
	}
}

func slackInlineSupportWarning(native []int, total int) SlackWarning {
	if len(native) == 1 {
		return SlackWarning{
			Code:    "table_needs_inline_support",
			Message: fmt.Sprintf("%s pastes as a native table in Slack composers that place tables among other content. Older Slack composers attach a pasted table only when it is the whole message, and paste this one as text rows. If it arrives as text rows, copy the table as a separate message.", slackTableName(native[0], total)),
			Table:   native[0],
		}
	}
	names := make([]string, len(native))
	for i, number := range native {
		names[i] = fmt.Sprint(number)
	}
	list := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	return SlackWarning{
		Code:    "table_needs_inline_support",
		Message: fmt.Sprintf("Tables %s paste as native tables in Slack composers that place tables among other content. Older Slack composers attach a pasted table only when it is the whole message, and paste these as text rows. If they arrive as text rows, copy each table as a separate message.", list),
	}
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
	position := 0
	for _, table := range r.tables {
		if !table.native {
			continue
		}
		if text := slackRichTextElements(r.ops[position:table.start]); len(text) > 0 {
			blocks = append(blocks, slackRichText(text...))
		}
		blocks = append(blocks, table.block)
		position = table.end
	}
	if text := slackRichTextElements(r.ops[position:]); len(text) > 0 {
		blocks = append(blocks, slackRichText(text...))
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
	case l.attrs[slackDividerAttr] == true:
		return "divider"
	case l.attrs["header"] != nil:
		return "header"
	default:
		return "text"
	}
}

func (l slackLine) language() string {
	language, _ := l.attrs[slackLanguageAttr].(string)
	return language
}

func (l slackLine) standalone() bool {
	kind := l.kind()
	return kind == "header" || kind == "divider"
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
	lines = dropBlankLinesAroundStandalone(lines)

	var elements []map[string]any
	for i := 0; i < len(lines); {
		kind, border, language := lines[i].kind(), lines[i].border(), lines[i].language()
		j := i + 1
		for !lines[i].standalone() && j < len(lines) && lines[j].kind() == kind && lines[j].border() == border && lines[j].language() == language {
			j++
		}
		group := lines[i:j]
		switch kind {
		case "header":
			elements = append(elements, slackHeader(group[0]))
		case "divider":
			elements = append(elements, map[string]any{"type": "rich_text_divider"})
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
	if language := lines[0].language(); language != "" {
		element["language"] = language
	}
	if border > 0 {
		element["border"] = border
	}
	return element
}

const slackMaxHeaderLevel = 3

func slackHeader(line slackLine) map[string]any {
	level, _ := line.attrs["header"].(int)
	level = min(max(level, 1), slackMaxHeaderLevel)
	inserts := make([]slackOp, len(line.inserts))
	for i, op := range line.inserts {
		attrs := copyAttrs(op.Attributes)
		delete(attrs, "bold")
		inserts[i] = slackOp{Insert: op.Insert, Attributes: attrs}
	}
	return map[string]any{"type": "rich_text_header", "level": level, "elements": slackInlineElements(inserts)}
}

func dropBlankLinesAroundStandalone(lines []slackLine) []slackLine {
	kept := make([]slackLine, 0, len(lines))
	for i, line := range lines {
		if line.blank() && ((i > 0 && lines[i-1].standalone()) || (i+1 < len(lines) && lines[i+1].standalone())) {
			continue
		}
		kept = append(kept, line)
	}
	return kept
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
