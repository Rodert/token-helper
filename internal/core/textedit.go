// Targeted text editing for TOML/.env configs, preserving comments and order.
package core

import (
	"os"
	"strconv"
	"strings"
)

// 本文件是定向文本编辑工具：对 TOML 与 .env 只改托管行/段落，
// 其余内容（注释、顺序、用户自加配置）逐字保留。

func tomlQuote(s string) string { return strconv.Quote(s) }

// tomlTopLevel 返回第一个 [section] 之前的顶层文本。
func tomlTopLevel(content string) string {
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "[") {
			return strings.Join(lines[:i], "\n")
		}
	}
	return content
}

// tomlSection 返回指定段落的文本（不含段落头），不存在返回空。
func tomlSection(content, name string) string {
	lines := strings.Split(content, "\n")
	header := "[" + name + "]"
	in := false
	var out []string
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") {
			in = t == header
			continue
		}
		if in {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}

// tomlStringValue 从一段 TOML 文本中取 key = "value" 的值。
func tomlStringValue(text, key string) string {
	for _, ln := range strings.Split(text, "\n") {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		if unq, err := strconv.Unquote(v); err == nil {
			return unq
		}
		return strings.Trim(v, `"'`)
	}
	return ""
}

// tomlSetTopLevel 设置顶层 key = "value"：已有则替换该行，
// 没有则插入到第一个段落之前（保持顶层语义）。
func tomlSetTopLevel(content, key, value string) string {
	newLine := key + " = " + tomlQuote(value)
	lines := strings.Split(content, "\n")
	firstSection := len(lines)
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") {
			firstSection = i
			break
		}
		if strings.HasPrefix(t, "#") {
			continue
		}
		if k, _, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = newLine
			return strings.Join(lines, "\n")
		}
	}
	// 插入到顶层末尾（第一个段落之前），并保证与段落间有空行分隔。
	head := lines[:firstSection]
	tail := lines[firstSection:]
	for len(head) > 0 && strings.TrimSpace(head[len(head)-1]) == "" {
		head = head[:len(head)-1]
	}
	out := append([]string{}, head...)
	out = append(out, newLine)
	if len(tail) > 0 {
		out = append(out, "")
		out = append(out, tail...)
	} else {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// tomlReplaceSection 替换或追加一个段落，其他段落原样保留。
func tomlReplaceSection(content, name, section string) string {
	header := "[" + name + "]"
	lines := strings.Split(content, "\n")
	start, end := -1, len(lines)
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if !strings.HasPrefix(t, "[") {
			continue
		}
		if start == -1 && t == header {
			start = i
			continue
		}
		if start != -1 {
			end = i
			break
		}
	}
	secLines := strings.Split(strings.TrimRight(section, "\n"), "\n")
	if start == -1 {
		out := strings.TrimRight(content, "\n")
		if out != "" {
			out += "\n\n"
		}
		return out + strings.Join(secLines, "\n") + "\n"
	}
	var out []string
	out = append(out, lines[:start]...)
	out = append(out, secLines...)
	if end < len(lines) {
		out = append(out, "")
		out = append(out, lines[end:]...)
	} else {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

// readDotEnv 解析 .env 文件为 map（仅用于摘要展示）。
func readDotEnv(path string) map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, ln := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		t = strings.TrimPrefix(t, "export ")
		k, v, ok := strings.Cut(t, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

// setDotEnv 设置 .env 中的一个键：已有替换该行，没有追加；其他行原样保留。
func setDotEnv(content, key, value string) string {
	newLine := key + "=" + value
	if content == "" {
		return newLine + "\n"
	}
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			continue
		}
		tt := strings.TrimPrefix(t, "export ")
		if k, _, ok := strings.Cut(tt, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = newLine
			return strings.Join(lines, "\n")
		}
	}
	out := strings.TrimRight(content, "\n")
	return out + "\n" + newLine + "\n"
}

// tomlSetSectionKey 设置某段落内的 key = "value"：段不存在则追加段，
// 段内已有 key 则替换该行，否则插到段末尾；其他内容原样保留。
func tomlSetSectionKey(content, section, key, value string) string {
	header := "[" + section + "]"
	newLine := key + " = " + tomlQuote(value)
	lines := strings.Split(content, "\n")
	start, end := -1, len(lines)
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if !strings.HasPrefix(t, "[") {
			continue
		}
		if start == -1 && t == header {
			start = i
			continue
		}
		if start != -1 {
			end = i
			break
		}
	}
	if start == -1 {
		out := strings.TrimRight(content, "\n")
		if out != "" {
			out += "\n\n"
		}
		return out + header + "\n" + newLine + "\n"
	}
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "#") {
			continue
		}
		if k, _, ok := strings.Cut(t, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = newLine
			return strings.Join(lines, "\n")
		}
	}
	insert := end
	for insert > start+1 && strings.TrimSpace(lines[insert-1]) == "" {
		insert--
	}
	out := append([]string{}, lines[:insert]...)
	out = append(out, newLine)
	out = append(out, lines[insert:]...)
	return strings.Join(out, "\n")
}

// tomlRemoveManagedModelSections 删除带 "# managed by token-helper" 标记的
// [model."..."] 段（keepModel 的段除外，稍后会被整体替换），
// 用户自加模型段与其他段落原样保留。
func tomlRemoveManagedModelSections(content, keepModel string) string {
	lines := strings.Split(content, "\n")
	type span struct{ start, end int }
	var spans []span
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if !strings.HasPrefix(t, "[model.") {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "[") {
				end = j
				break
			}
		}
		managed := false
		for _, l := range lines[i:end] {
			if strings.TrimSpace(l) == "# managed by token-helper" {
				managed = true
			}
		}
		if managed && t != "[model."+tomlQuote(keepModel)+"]" {
			spans = append(spans, span{i, end})
		}
	}
	if len(spans) == 0 {
		return content
	}
	remove := make([]bool, len(lines))
	for _, sp := range spans {
		for i := sp.start; i < sp.end; i++ {
			remove[i] = true
		}
	}
	var out []string
	for i, ln := range lines {
		if !remove[i] {
			out = append(out, ln)
		}
	}
	return strings.Join(out, "\n")
}
