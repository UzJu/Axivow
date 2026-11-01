// Package jsonc 提供保留字节布局的 JSONC（带注释 JSON）编辑能力，用于增量维护
// 第三方产品配置（例如 Qoder settings.json 的 hooks 字段）。
//
// 解析器只记录顶层对象、hooks 对象与事件数组的结构位置；编辑时只替换自有条目
// 涉及的字节，其余内容（注释、空行、键顺序、CRLF、BOM）原样保留。任何语法错误
// 都返回 error，调用方不得写回原文件。
package jsonc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type kind int

const (
	kindObject kind = iota
	kindArray
	kindScalar
)

// member 是对象成员：名称与值的位置。
type member struct {
	name     string
	keyStart int
	val      *value
}

// value 是带字节位置的值节点。
type value struct {
	kind  kind
	start int
	end   int
	// 对象成员（仅 kindObject）
	members []member
	// 数组元素（仅 kindArray）
	elems []*value
}

// document 是解析结果。
type document struct {
	data   []byte
	root   *value
	hasBOM bool
}

// Parse 解析 JSONC 文档。空内容返回空对象文档；顶层必须是对象。
func Parse(data []byte) (*document, error) {
	doc := &document{data: data}
	body := data
	if len(body) >= 3 && body[0] == 0xEF && body[1] == 0xBB && body[2] == 0xBF {
		doc.hasBOM = true
		body = body[3:]
	}
	if len(bytes.TrimSpace(body)) == 0 {
		doc.root = &value{kind: kindObject, start: 0, end: 0}
		return doc, nil
	}
	p := &parser{data: body}
	p.skipSpace()
	v, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos != len(body) {
		return nil, fmt.Errorf("JSONC 第 %d 字节后存在多余内容", p.pos)
	}
	if v.kind != kindObject {
		return nil, errors.New("JSONC 顶层必须是 JSON 对象")
	}
	doc.root = v
	return doc, nil
}

// Hooks 返回 hooks 对象的原始成员视图；不存在或不是对象时返回错误。
func (d *document) Hooks() (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	hooks := d.findMember(d.root, "hooks")
	if hooks == nil || hooks.val.kind != kindObject {
		return out, nil
	}
	for _, m := range hooks.val.members {
		out[m.name] = json.RawMessage(d.slice(m.val))
	}
	return out, nil
}

func (d *document) slice(v *value) []byte {
	start, end := v.start, v.end
	offset := 0
	if d.hasBOM {
		offset = 3
	}
	if start < 0 || end > len(d.data)-offset {
		return nil
	}
	return d.data[start+offset : end+offset]
}

func (d *document) findMember(obj *value, name string) *member {
	if obj == nil || obj.kind != kindObject {
		return nil
	}
	for i := range obj.members {
		if obj.members[i].name == name {
			return &obj.members[i]
		}
	}
	return nil
}

// UpsertManagedGroup 在 hooks.<event> 数组中插入或替换一个完整 matcher group。
// owned 判定哪些现有元素属于 Axivow：匹配的第一个元素被替换，其余被移除。
// 编辑只改动自有条目所在字节，注释与其他条目保持不变。
func UpsertManagedGroup(raw []byte, event string, owned func([]byte) bool, group []byte) ([]byte, error) {
	doc, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	if !json.Valid(group) {
		return nil, errors.New("待写入的 hook group 不是合法 JSON")
	}
	edits := []edit{}
	if len(bytes.TrimSpace(raw[doc.bomLen():])) == 0 {
		return doc.newDocument(event, group), nil
	}
	hooks := doc.findMember(doc.root, "hooks")
	if hooks == nil {
		text := doc.newObjectMember(doc.root, "hooks", doc.newHooksObject(event, group), "")
		edits = append(edits, doc.insertAtObjectEnd(doc.root, text))
		return doc.apply(edits), nil
	}
	if hooks.val.kind != kindObject {
		return nil, errors.New("settings.json 的 hooks 字段必须是 JSON 对象")
	}
	ev := doc.findMember(hooks.val, event)
	if ev == nil {
		text := doc.newArrayMember(hooks.val, event, group)
		edits = append(edits, doc.insertAtObjectEnd(hooks.val, text))
		return doc.apply(edits), nil
	}
	if ev.val.kind != kindArray {
		return nil, fmt.Errorf("settings.json 的 hooks.%s 必须是数组", event)
	}
	edits = append(edits, dArrayUpsert(doc, ev.val, owned, group)...)
	return doc.apply(edits), nil
}

// RemoveManagedGroups 删除 hooks 下所有满足 owned 的 matcher group。组空删组、
// 事件空删事件；不删除整个文件或 hooks 字段以外的内容。
func RemoveManagedGroups(raw []byte, owned func([]byte) bool) ([]byte, error) {
	doc, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	hooks := doc.findMember(doc.root, "hooks")
	if hooks == nil || hooks.val.kind != kindObject {
		return raw, nil
	}
	var edits []edit
	removeMember := make([]bool, len(hooks.val.members))
	changedAny := false
	for i := range hooks.val.members {
		m := &hooks.val.members[i]
		if m.val.kind != kindArray {
			continue
		}
		remove, changed := dArrayRemove(doc, m.val, owned)
		if !changed {
			continue
		}
		changedAny = true
		if remove {
			removeMember[i] = true
		} else {
			edits = append(edits, dArrayRemoveEdits(doc, m.val, owned)...)
		}
	}
	for _, run := range memberRuns(removeMember) {
		edits = append(edits, dMemberRunEdits(doc, hooks.val, run)...)
	}
	if !changedAny {
		return raw, nil
	}
	return doc.apply(edits), nil
}

// memberRuns 返回连续待删除成员区间（闭区间下标）。
func memberRuns(remove []bool) [][2]int {
	var runs [][2]int
	for i := 0; i < len(remove); i++ {
		if !remove[i] {
			continue
		}
		j := i
		for j+1 < len(remove) && remove[j+1] {
			j++
		}
		runs = append(runs, [2]int{i, j})
		i = j
	}
	return runs
}

// dMemberRunEdits 返回删除一段连续对象成员所需的编辑范围（含相邻逗号之一）。
func dMemberRunEdits(doc *document, obj *value, run [2]int) []edit {
	i, j := run[0], run[1]
	switch {
	case j < len(obj.members)-1:
		return []edit{{start: doc.offset(obj.members[i].keyStart), end: doc.offset(obj.members[j+1].keyStart)}}
	case i > 0:
		return []edit{{start: doc.offset(obj.members[i-1].val.end), end: doc.offset(obj.members[j].val.end)}}
	default:
		return []edit{{start: doc.offset(obj.members[i].keyStart), end: doc.offset(obj.members[j].val.end)}}
	}
}

// dArrayUpsert 计算事件数组内的替换/删除编辑。第一个自有元素被替换为新 group，
// 其余自有元素按连续区间删除，避免编辑区间重叠。
func dArrayUpsert(doc *document, arr *value, owned func([]byte) bool, group []byte) []edit {
	var edits []edit
	replaced := false
	replaceIdx := -1
	for i, elem := range arr.elems {
		if owned(doc.slice(elem)) {
			replaceIdx = i
			break
		}
	}
	if replaceIdx >= 0 {
		elem := arr.elems[replaceIdx]
		edits = append(edits, edit{start: doc.offset(elem.start), end: doc.offset(elem.end), text: doc.indentElement(group, elem.start)})
		replaced = true
	}
	for _, run := range ownedRuns(doc, arr, owned, replaceIdx) {
		edits = append(edits, runRemovalEdits(doc, arr, run)...)
	}
	if !replaced {
		edits = append(edits, doc.appendElement(arr, group))
	}
	return edits
}

// ownedRuns 返回连续自有元素区间（闭区间下标），跳过 skip 指向的元素。
func ownedRuns(doc *document, arr *value, owned func([]byte) bool, skip int) [][2]int {
	var runs [][2]int
	for i := 0; i < len(arr.elems); i++ {
		if i == skip || !owned(doc.slice(arr.elems[i])) {
			continue
		}
		j := i
		for j+1 < len(arr.elems) && j+1 != skip && owned(doc.slice(arr.elems[j+1])) {
			j++
		}
		runs = append(runs, [2]int{i, j})
		i = j
	}
	return runs
}

// runRemovalEdits 返回删除一段连续元素所需的编辑范围，包含相邻逗号之一。
func runRemovalEdits(doc *document, arr *value, run [2]int) []edit {
	i, j := run[0], run[1]
	switch {
	case j < len(arr.elems)-1:
		return []edit{{start: doc.offset(arr.elems[i].start), end: doc.offset(arr.elems[j+1].start)}}
	case i > 0:
		return []edit{{start: doc.offset(arr.elems[i-1].end), end: doc.offset(arr.elems[j].end)}}
	default:
		return []edit{{start: doc.offset(arr.elems[i].start), end: doc.offset(arr.elems[j].end)}}
	}
}

// dArrayRemove 判断删除自有元素后数组是否为空，并返回是否有变化。
func dArrayRemove(doc *document, arr *value, owned func([]byte) bool) (empty bool, changed bool) {
	remaining := 0
	for _, elem := range arr.elems {
		if owned(doc.slice(elem)) {
			changed = true
			continue
		}
		remaining++
	}
	return remaining == 0, changed
}

// dArrayRemoveEdits 计算删除自有元素的编辑（保留其他元素与逗号结构）。
func dArrayRemoveEdits(doc *document, arr *value, owned func([]byte) bool) []edit {
	var edits []edit
	for _, run := range ownedRuns(doc, arr, owned, -1) {
		edits = append(edits, runRemovalEdits(doc, arr, run)...)
	}
	return edits
}

// dRemoveMemberEdits 返回删除对象第 i 个成员的编辑。
func dRemoveMemberEdits(obj *value, i int) []edit {
	m := obj.members[i]
	if i < len(obj.members)-1 {
		return []edit{{start: m.keyStart, end: obj.members[i+1].keyStart}}
	}
	if i > 0 {
		return []edit{{start: obj.members[i-1].val.end, end: m.val.end}}
	}
	return []edit{{start: m.keyStart, end: m.val.end}}
}

// newArrayMember 生成向 hooks 对象追加事件数组的文本。
func (d *document) newArrayMember(obj *value, event string, group []byte) []byte {
	indent := d.memberIndent(obj)
	unit := d.indentUnit()
	inner := indent + unit
	var b bytes.Buffer
	b.WriteString("\n")
	b.WriteString(indent)
	b.WriteString(quote(event))
	b.WriteString(": [\n")
	b.WriteString(inner)
	b.Write(rawIndented(group, inner, unit))
	b.WriteString("\n")
	b.WriteString(indent)
	b.WriteString("]")
	return b.Bytes()
}

// newHooksObject 生成新建 hooks 对象的文本。
func (d *document) newHooksObject(event string, group []byte) []byte {
	indent := d.memberIndent(d.root)
	unit := d.indentUnit()
	inner := indent + unit
	var b bytes.Buffer
	b.WriteString("{\n")
	b.WriteString(inner)
	b.WriteString(quote(event))
	b.WriteString(": [\n")
	b.WriteString(inner + unit)
	b.Write(rawIndented(group, inner+unit, unit))
	b.WriteString("\n")
	b.WriteString(inner)
	b.WriteString("]\n")
	b.WriteString(indent)
	b.WriteString("}")
	return b.Bytes()
}

// newObjectMember 生成向对象追加成员的文本；valueJSON 已包含自身换行与缩进。
func (d *document) newObjectMember(obj *value, name string, valueJSON []byte, _ string) []byte {
	indent := d.memberIndent(obj)
	prefixed := bytes.ReplaceAll(valueJSON, []byte("\n"), append([]byte("\n"), indent...))
	var b bytes.Buffer
	b.WriteString("\n")
	b.WriteString(indent)
	b.WriteString(quote(name))
	b.WriteString(": ")
	b.Write(prefixed)
	return b.Bytes()
}

// insertAtObjectEnd 返回在对象最后一个成员之后插入文本的编辑（没有成员时紧跟
// 左花括号）。插入点避开右花括号前的空行与注释。
func (d *document) insertAtObjectEnd(obj *value, text []byte) edit {
	pos := obj.start + 1
	if len(obj.members) > 0 {
		pos = obj.members[len(obj.members)-1].val.end
	}
	comma := []byte{}
	if len(obj.members) > 0 {
		comma = []byte(",")
	}
	return edit{start: d.offset(pos), end: d.offset(pos), text: append(comma, text...)}
}

// appendElement 返回向数组末尾追加元素的编辑。
func (d *document) appendElement(arr *value, group []byte) edit {
	pos := arr.start + 1
	if len(arr.elems) > 0 {
		pos = arr.elems[len(arr.elems)-1].end
	}
	closeIndent := d.lineIndent(arr.start)
	unit := d.indentUnit()
	inner := closeIndent + unit
	var b bytes.Buffer
	comma := []byte{}
	if len(arr.elems) > 0 {
		comma = []byte(",")
	}
	b.Write(comma)
	b.WriteString("\n")
	b.WriteString(inner)
	b.Write(rawIndented(group, inner, unit))
	b.WriteString("\n")
	b.WriteString(closeIndent)
	return edit{start: d.offset(pos), end: d.offset(pos), text: b.Bytes()}
}

// newDocument 为空白文件生成完整文档。
func (d *document) newDocument(event string, group []byte) []byte {
	unit := d.indentUnit()
	inner := unit + unit
	item := inner + unit
	var b bytes.Buffer
	if d.hasBOM {
		b.Write([]byte{0xEF, 0xBB, 0xBF})
	}
	b.WriteString("{\n")
	b.WriteString(unit + quote("hooks") + ": {\n")
	b.WriteString(inner + quote(event) + ": [\n")
	b.WriteString(item)
	b.Write(rawIndented(group, item, unit))
	b.WriteString("\n" + inner + "]\n")
	b.WriteString(unit + "}\n}\n")
	return b.Bytes()
}

// indentElement 返回替换元素的缩进字节。
func (d *document) indentElement(group []byte, pos int) []byte {
	indent := d.lineIndent(pos)
	return rawIndented(group, indent, d.indentUnit())
}

// memberIndent 返回对象成员应有的缩进：有成员时取首个成员行缩进，否则取对象
// 所在行缩进 + 一个单位。
func (d *document) memberIndent(obj *value) string {
	if len(obj.members) > 0 {
		return d.lineIndent(obj.members[0].keyStart)
	}
	return d.lineIndent(obj.start) + d.indentUnit()
}

// lineIndent 返回 pos 所在行的前导空白。
func (d *document) lineIndent(pos int) string {
	if pos <= 0 {
		return ""
	}
	start := pos
	for start > 0 && d.data[d.offset(start-1)] != '\n' {
		start--
	}
	end := start
	for end < len(d.data)-d.bomLen() {
		c := d.data[d.offset(end)]
		if c != ' ' && c != '\t' {
			break
		}
		end++
	}
	return string(d.data[d.offset(start):d.offset(end)])
}

// indentUnit 检测文件缩进单位；默认两个空格。
func (d *document) indentUnit() string {
	lines := strings.Split(string(d.data), "\n")
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" || trimmed == line {
			continue
		}
		unit := line[:len(line)-len(trimmed)]
		return unit
	}
	return "  "
}

func (d *document) bomLen() int {
	if d.hasBOM {
		return 3
	}
	return 0
}

// offset 把（去掉 BOM 后的）位置转换为原始字节位置。
func (d *document) offset(pos int) int { return pos + d.bomLen() }

// apply 应用编辑并返回新字节；编辑必须互不重叠。
func (d *document) apply(edits []edit) []byte {
	if len(edits) == 0 {
		return d.data
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b bytes.Buffer
	cursor := 0
	for _, e := range edits {
		if e.start < cursor || e.end < e.start || e.end > len(d.data) {
			continue
		}
		b.Write(d.data[cursor:e.start])
		b.Write(e.text)
		cursor = e.end
	}
	b.Write(d.data[cursor:])
	return b.Bytes()
}

type edit struct {
	start, end int
	text       []byte
}

// rawIndented 把 JSON 字节重新缩进到 baseIndent。
func rawIndented(raw []byte, baseIndent, unit string) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, baseIndent, unit); err != nil {
		return raw
	}
	return out.Bytes()
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// parser 是只记录结构位置的最小 JSONC 扫描器。
type parser struct {
	data []byte
	pos  int
}

func (p *parser) skipSpace() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		case '/':
			if p.pos+1 < len(p.data) && p.data[p.pos+1] == '/' {
				p.pos += 2
				for p.pos < len(p.data) && p.data[p.pos] != '\n' {
					p.pos++
				}
				continue
			}
			if p.pos+1 < len(p.data) && p.data[p.pos+1] == '*' {
				p.pos += 2
				for p.pos+1 < len(p.data) && !(p.data[p.pos] == '*' && p.data[p.pos+1] == '/') {
					p.pos++
				}
				if p.pos+1 < len(p.data) {
					p.pos += 2
				}
				continue
			}
			return
		default:
			return
		}
	}
}

func (p *parser) parseValue() (*value, error) {
	p.skipSpace()
	if p.pos >= len(p.data) {
		return nil, errors.New("JSONC 意外结束")
	}
	switch p.data[p.pos] {
	case '{':
		return p.parseObject()
	case '[':
		return p.parseArray()
	case '"':
		start := p.pos
		if err := p.skipString(); err != nil {
			return nil, err
		}
		return &value{kind: kindScalar, start: start, end: p.pos}, nil
	default:
		start := p.pos
		for p.pos < len(p.data) && !isDelimiter(p.data[p.pos]) {
			p.pos++
		}
		if p.pos == start {
			return nil, fmt.Errorf("JSONC 第 %d 字节有非法字符", p.pos)
		}
		return &value{kind: kindScalar, start: start, end: p.pos}, nil
	}
}

func (p *parser) parseObject() (*value, error) {
	v := &value{kind: kindObject, start: p.pos}
	p.pos++ // {
	for {
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, errors.New("JSONC 对象未闭合")
		}
		if p.data[p.pos] == '}' {
			p.pos++
			v.end = p.pos
			return v, nil
		}
		if p.data[p.pos] != '"' {
			return nil, fmt.Errorf("JSONC 第 %d 字节应为对象键字符串", p.pos)
		}
		keyStart := p.pos
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return nil, fmt.Errorf("JSONC 第 %d 字节缺少冒号", p.pos)
		}
		p.pos++
		p.skipSpace()
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		v.members = append(v.members, member{name: key, keyStart: keyStart, val: val})
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, errors.New("JSONC 对象未闭合")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			v.end = p.pos
			return v, nil
		default:
			return nil, fmt.Errorf("JSONC 第 %d 字节缺少逗号或右花括号", p.pos)
		}
	}
}

func (p *parser) parseArray() (*value, error) {
	v := &value{kind: kindArray, start: p.pos}
	p.pos++ // [
	for {
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, errors.New("JSONC 数组未闭合")
		}
		if p.data[p.pos] == ']' {
			p.pos++
			v.end = p.pos
			return v, nil
		}
		elem, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		v.elems = append(v.elems, elem)
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, errors.New("JSONC 数组未闭合")
		}
		switch p.data[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			v.end = p.pos
			return v, nil
		default:
			return nil, fmt.Errorf("JSONC 第 %d 字节缺少逗号或右方括号", p.pos)
		}
	}
}

// skipString 跳过字符串（含转义），不修改 p.data。
func (p *parser) skipString() error {
	if p.data[p.pos] != '"' {
		return errors.New("JSONC 字符串必须以引号开始")
	}
	p.pos++
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case '\\':
			p.pos += 2
		case '"':
			p.pos++
			return nil
		default:
			p.pos++
		}
	}
	return errors.New("JSONC 字符串未闭合")
}

// parseString 解析并返回解码后的字符串。
func (p *parser) parseString() (string, error) {
	start := p.pos
	if err := p.skipString(); err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(p.data[start:p.pos], &s); err != nil {
		return "", err
	}
	return s, nil
}

func isDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ',', '}', ']', ':', '{', '[':
		return true
	default:
		return false
	}
}

// ParseHooks 返回 hooks 对象的结构化视图（只读），用于旁路检测与完整性校验。
func ParseHooks(raw []byte) (map[string]json.RawMessage, error) {
	doc, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	return doc.Hooks()
}

// TopLevel 返回顶层对象的键值视图（只读），用于读取 hooks 之外的设置。
func TopLevel(raw []byte) (map[string]json.RawMessage, error) {
	doc, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(doc.root.members))
	for _, m := range doc.root.members {
		out[m.name] = json.RawMessage(doc.slice(m.val))
	}
	return out, nil
}

// StripComments 移除 // 与 /* */ 注释（字符串内不处理），用于把 JSONC 交给
// encoding/json 解析；注释字节替换为空格以保留原始偏移。
func StripComments(data []byte) []byte {
	out := append([]byte(nil), data...)
	inString := false
	for i := 0; i < len(out); i++ {
		c := out[i]
		if inString {
			if c == '\\' {
				i++
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			continue
		}
		if c == '/' && i+1 < len(out) {
			if out[i+1] == '/' {
				out[i], out[i+1] = ' ', ' '
				i += 2
				for i < len(out) && out[i] != '\n' {
					out[i] = ' '
					i++
				}
				i--
				continue
			}
			if out[i+1] == '*' {
				out[i], out[i+1] = ' ', ' '
				i += 2
				for i+1 < len(out) && !(out[i] == '*' && out[i+1] == '/') {
					if out[i] != '\n' {
						out[i] = ' '
					}
					i++
				}
				if i+1 < len(out) {
					out[i], out[i+1] = ' ', ' '
					i++
				}
				continue
			}
		}
	}
	return out
}
