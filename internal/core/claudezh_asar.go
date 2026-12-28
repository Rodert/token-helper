package core

// ASAR (Electron) frontend layout support for Claude Desktop 4.29+:
// ion-dist.asar is extracted to a temp work dir, patched like the loose
// ion-dist directory (zh-CN resource + en-US merge + language whitelist),
// repacked with per-file SHA256 integrity, and the ElectronAsarIntegrity
// header hash in Info.plist plus the Electron Framework digest slot are
// synced (mechanism referenced from javaht/claude-desktop-zh-cn and
// good9527/Claude-Desktop-Chinese, both MIT; reimplemented here).
import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const asarIntegrityBlock = 4 * 1024 * 1024

var integrityDigestSentinel = []byte("AGbevlPCksUGKNL8TSn7wGmJEuJsXb2A")

type asarArchive struct {
	headerSize int
	headerStr  string
	header     map[string]any
	data       []byte
}

func align4(v int) int { return v + ((4 - v%4) % 4) }

func readAsar(path string) (*asarArchive, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < 16 || binary.LittleEndian.Uint32(data[0:]) != 4 {
		return nil, fmt.Errorf("不支持的 asar 头：%s", path)
	}
	headerSize := int(binary.LittleEndian.Uint32(data[4:]))
	if headerSize <= 0 || len(data) < 8+headerSize {
		return nil, fmt.Errorf("asar 头损坏：%s", path)
	}
	pickle := data[8 : 8+headerSize]
	payload := int(binary.LittleEndian.Uint32(pickle[0:]))
	strSize := int(int32(binary.LittleEndian.Uint32(pickle[4:])))
	if payload != align4(4+strSize) || headerSize != 4+payload || 8+strSize > len(pickle) {
		return nil, fmt.Errorf("asar 头 pickle 不支持：%s", path)
	}
	headerStr := string(pickle[8 : 8+strSize])
	var header map[string]any
	if err := json.Unmarshal([]byte(headerStr), &header); err != nil {
		return nil, fmt.Errorf("asar 头 JSON 无效：%w", err)
	}
	return &asarArchive{headerSize, headerStr, header, data}, nil
}

func (a *asarArchive) entries() map[string]map[string]any {
	out := map[string]map[string]any{}
	var walk func(prefix string, node map[string]any)
	walk = func(prefix string, node map[string]any) {
		files, _ := node["files"].(map[string]any)
		for name, child := range files {
			cm, _ := child.(map[string]any)
			if cm == nil {
				continue
			}
			rel := name
			if prefix != "" {
				rel = prefix + "/" + name
			}
			if _, isDir := cm["files"]; isDir {
				walk(rel, cm)
			} else {
				out[rel] = cm
			}
		}
	}
	walk("", a.header)
	return out
}

func (a *asarArchive) entry(rel string) []byte {
	e := a.entries()[rel]
	if e == nil || e["unpacked"] == true {
		return nil
	}
	off, _ := strconv.Atoi(fmt.Sprint(e["offset"]))
	size := int(e["size"].(float64))
	start := 8 + a.headerSize + off
	if off < 0 || size < 0 || start+size > len(a.data) {
		return nil
	}
	return a.data[start : start+size]
}

func (a *asarArchive) headerHash() string {
	h := sha256.Sum256([]byte(a.headerStr))
	return hex.EncodeToString(h[:])
}

// extractAsar expands ion-dist.asar into dest (which becomes ion-dist/),
// returning unpacked relative paths to preserve on repack.
func extractAsar(asarPath, dest string) (map[string]bool, map[string]bool, error) {
	a, err := readAsar(asarPath)
	if err != nil {
		return nil, nil, err
	}
	unpacked := map[string]bool{}
	executable := map[string]bool{}
	unpackedRoot := asarPath + ".unpacked"
	for rel, e := range a.entries() {
		parts := strings.Split(rel, "/")
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.Contains(part, "\\") {
				return nil, nil, fmt.Errorf("asar 包含不安全路径：%s", rel)
			}
		}
		if e["link"] != nil {
			return nil, nil, fmt.Errorf("暂不支持包含软链接的 asar：%s", rel)
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, nil, err
		}
		if e["executable"] == true {
			executable[rel] = true
		}
		if e["unpacked"] == true {
			unpacked[rel] = true
			data, err := os.ReadFile(filepath.Join(unpackedRoot, filepath.FromSlash(rel)))
			if err != nil {
				return nil, nil, fmt.Errorf("asar unpacked 文件缺失：%s", rel)
			}
			if err := os.WriteFile(target, data, 0o644); err != nil {
				return nil, nil, err
			}
			continue
		}
		data := a.entry(rel)
		if data == nil {
			return nil, nil, fmt.Errorf("asar 文件边界无效：%s", rel)
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, nil, err
		}
	}
	return unpacked, executable, nil
}

func asarIntegrity(data []byte) map[string]any {
	var blocks []string
	for off := 0; off < len(data); off += asarIntegrityBlock {
		end := off + asarIntegrityBlock
		if end > len(data) {
			end = len(data)
		}
		h := sha256.Sum256(data[off:end])
		blocks = append(blocks, hex.EncodeToString(h[:]))
	}
	if len(blocks) == 0 {
		h := sha256.Sum256(nil)
		blocks = []string{hex.EncodeToString(h[:])}
	}
	h := sha256.Sum256(data)
	return map[string]any{"algorithm": "SHA256", "hash": hex.EncodeToString(h[:]),
		"blockSize": asarIntegrityBlock, "blocks": blocks}
}

// buildAsar packs srcDir into an Electron-compatible asar at dest.
func buildAsar(srcDir, dest string, unpacked, executable map[string]bool) error {
	type item struct {
		path, rel string
		entry     map[string]any
	}
	var items []item
	header := map[string]any{"files": map[string]any{}}
	var walk func(dir string, node map[string]any) error
	walk = func(dir string, node map[string]any) error {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
		files := node["files"].(map[string]any)
		for _, ent := range ents {
			p := filepath.Join(dir, ent.Name())
			if ent.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("asar 源目录包含软链接：%s", p)
			}
			if ent.IsDir() {
				child := map[string]any{"files": map[string]any{}}
				files[ent.Name()] = child
				if err := walk(p, child); err != nil {
					return err
				}
			} else if ent.Type().IsRegular() {
				rel, _ := filepath.Rel(srcDir, p)
				rel = filepath.ToSlash(rel)
				info, err := ent.Info()
				if err != nil {
					return err
				}
				entry := map[string]any{"size": info.Size()}
				files[ent.Name()] = entry
				items = append(items, item{p, rel, entry})
			}
		}
		return nil
	}
	if err := walk(srcDir, header); err != nil {
		return err
	}
	offset := int64(0)
	for _, it := range items {
		data, err := os.ReadFile(it.path)
		if err != nil {
			return err
		}
		it.entry["offset"] = strconv.FormatInt(offset, 10)
		it.entry["integrity"] = asarIntegrity(data)
		if executable[it.rel] {
			it.entry["executable"] = true
		}
		if unpacked[it.rel] {
			it.entry["unpacked"] = true
			continue
		}
		offset += int64(len(data))
	}
	headerBytes, err := json.Marshal(header)
	if err != nil {
		return err
	}
	payload := align4(4 + len(headerBytes))
	var buf bytes.Buffer
	for _, v := range []uint32{4, uint32(4 + payload), uint32(payload), uint32(len(headerBytes))} {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	buf.Write(headerBytes)
	buf.Write(make([]byte, payload-4-len(headerBytes)))
	for _, it := range items {
		if unpacked[it.rel] {
			continue
		}
		data, err := os.ReadFile(it.path)
		if err != nil {
			return err
		}
		buf.Write(data)
	}
	if err := writeFileAtomic(dest, buf.Bytes(), 0o644); err != nil {
		return err
	}
	// unpacked 文件同步回 .unpacked 目录（内容可能被修补）。
	for rel := range unpacked {
		src := filepath.Join(srcDir, filepath.FromSlash(rel))
		dst := filepath.Join(dest+".unpacked", filepath.FromSlash(rel))
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(dst, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// --- Info.plist ElectronAsarIntegrity 同步（等长 hex 字节替换，兼容
// binary/XML plist；字典摘要槽需要完整字典，用最小 bplist 解析器读）。 ---

func claudeInfoPlistPath(res string) string {
	return filepath.Join(filepath.Dir(res), "Info.plist")
}
func claudeFrameworkPath(res string) string {
	return filepath.Join(filepath.Dir(res), "Frameworks", "Electron Framework.framework", "Versions", "A", "Electron Framework")
}

// parseBplistIntegrity 读 binary plist 的 ElectronAsarIntegrity 字典
// （key -> {algorithm, hash}）。解析不了返回 nil（XML plist 走字节替换）。
func parseBplistIntegrity(data []byte) map[string][2]string {
	if len(data) < 40 || string(data[:8]) != "bplist00" {
		return nil
	}
	trailer := data[len(data)-32:]
	offSize := int(trailer[6])
	refSize := int(trailer[7])
	numObj := int(binary.BigEndian.Uint64(trailer[8:]))
	topObj := int(binary.BigEndian.Uint64(trailer[16:]))
	offTable := int(binary.BigEndian.Uint64(trailer[24:]))
	if offSize == 0 || refSize == 0 || numObj <= 0 || offTable >= len(data) {
		return nil
	}
	offsets := make([]int, numObj)
	for i := 0; i < numObj; i++ {
		v := 0
		for j := 0; j < offSize; j++ {
			v = v<<8 | int(data[offTable+i*offSize+j])
		}
		offsets[i] = v
	}
	var parse func(idx int, depth int) any
	readLen := func(pos int, info int) (int, int) {
		if info != 0xF {
			return info, pos
		}
		marker := data[pos]
		n := 1 << (marker & 0xF)
		v := 0
		for i := 0; i < n; i++ {
			v = v<<8 | int(data[pos+1+i])
		}
		return v, pos + 1 + n
	}
	parse = func(idx int, depth int) any {
		if idx < 0 || idx >= numObj || depth > 20 {
			return nil
		}
		pos := offsets[idx]
		if pos >= len(data) {
			return nil
		}
		marker := data[pos]
		typ, info := marker>>4, int(marker&0xF)
		pos++
		switch typ {
		case 0x5, 0x6: // ascii / utf16 string
			n, p := readLen(pos, info)
			if typ == 0x5 {
				return string(data[p : p+n])
			}
			var sb strings.Builder
			for i := 0; i < n; i++ {
				sb.WriteRune(rune(binary.BigEndian.Uint16(data[p+i*2:])))
			}
			return sb.String()
		case 0xA: // array
			n, p := readLen(pos, info)
			out := make([]any, n)
			for i := 0; i < n; i++ {
				ref := 0
				for j := 0; j < refSize; j++ {
					ref = ref<<8 | int(data[p+i*refSize+j])
				}
				out[i] = parse(ref, depth+1)
			}
			return out
		case 0xD: // dict
			n, p := readLen(pos, info)
			out := map[string]any{}
			refs := func(base, i int) int {
				ref := 0
				for j := 0; j < refSize; j++ {
					ref = ref<<8 | int(data[base+i*refSize+j])
				}
				return ref
			}
			for i := 0; i < n; i++ {
				k, _ := parse(refs(p, i), depth+1).(string)
				out[k] = parse(refs(p+n*refSize, i), depth+1)
			}
			return out
		}
		return nil
	}
	root, _ := parse(topObj, 0).(map[string]any)
	integ, _ := root["ElectronAsarIntegrity"].(map[string]any)
	if integ == nil {
		return nil
	}
	out := map[string][2]string{}
	for k, v := range integ {
		m, _ := v.(map[string]any)
		if m == nil {
			continue
		}
		algo, _ := m["algorithm"].(string)
		hash, _ := m["hash"].(string)
		out[k] = [2]string{algo, hash}
	}
	return out
}

// parseIntegrityDict reads ElectronAsarIntegrity from binary or XML plist.
func parseIntegrityDict(data []byte) map[string][2]string {
	if m := parseBplistIntegrity(data); m != nil {
		return m
	}
	root := parseXMLPlistDict(data)
	integ, _ := root["ElectronAsarIntegrity"].(map[string]any)
	if integ == nil {
		return nil
	}
	out := map[string][2]string{}
	for k, v := range integ {
		m, _ := v.(map[string]any)
		if m == nil {
			continue
		}
		algo, _ := m["algorithm"].(string)
		hash, _ := m["hash"].(string)
		out[k] = [2]string{algo, hash}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func integrityDictDigest(integ map[string][2]string) []byte {
	keys := make([]string, 0, len(integ))
	for k := range integ {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte(integ[k][0]))
		h.Write([]byte(integ[k][1]))
	}
	return h.Sum(nil)
}

type frameworkSlot struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Data   string `json:"data"` // hex, 34 bytes
}

// syncAsarIntegrity 把新 asar 头哈希同步进 Info.plist 与 Framework 摘要槽。
// 返回被改的槽位原值（供还原）。plist 里没有该哈希（未声明完整性）则跳过。
func (e *Engine) syncAsarIntegrity(res, oldHash, newHash string) ([]frameworkSlot, error) {
	plistPath := claudeInfoPlistPath(res)
	data, err := os.ReadFile(plistPath)
	if err != nil || !bytes.Contains(data, []byte(oldHash)) {
		e.claudeZhLog("asar integrity: Info.plist 无旧头哈希，跳过同步")
		return nil, nil
	}
	integ := parseIntegrityDict(data)
	if integ == nil {
		return nil, fmt.Errorf("Info.plist 声明了 asar 完整性但字典解析失败，无法同步 Framework 摘要槽，汉化中止以免 Claude 无法启动")
	}
	updated := bytes.ReplaceAll(data, []byte(oldHash), []byte(newHash))
	if err := writeFileAtomic(plistPath, updated, 0o644); err != nil {
		return nil, fmt.Errorf("同步 Info.plist 完整性哈希失败：%w", err)
	}
	e.claudeZhLog("asar integrity: Info.plist 头哈希已同步")
	for k, v := range integ {
		if v[1] == oldHash {
			integ[k] = [2]string{v[0], newHash}
		}
	}
	digest := integrityDictDigest(integ)
	fwPath := claudeFrameworkPath(res)
	fw, err := os.ReadFile(fwPath)
	if err != nil {
		return nil, nil
	}
	var slots []frameworkSlot
	for start := 0; ; {
		idx := bytes.Index(fw[start:], integrityDigestSentinel)
		if idx < 0 {
			break
		}
		slot := start + idx + len(integrityDigestSentinel)
		if slot+34 <= len(fw) && fw[slot] == 1 {
			slots = append(slots, frameworkSlot{fwPath, slot, hex.EncodeToString(fw[slot : slot+34])})
			fw[slot+1] = 1
			copy(fw[slot+2:slot+34], digest)
		}
		start = start + idx + 1
	}
	if len(slots) > 0 {
		if err := writeFileAtomic(fwPath, fw, 0o755); err != nil {
			return nil, fmt.Errorf("同步 Electron Framework 摘要槽失败：%w", err)
		}
		e.claudeZhLog("asar integrity: Framework 摘要槽已同步 %d 处", len(slots))
	}
	return slots, nil
}

func (e *Engine) restoreFrameworkSlots(slots []frameworkSlot) {
	byPath := map[string][]frameworkSlot{}
	for _, s := range slots {
		byPath[s.Path] = append(byPath[s.Path], s)
	}
	for path, ss := range byPath {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, s := range ss {
			raw, err := hex.DecodeString(s.Data)
			if err == nil && s.Offset+len(raw) <= len(data) {
				copy(data[s.Offset:], raw)
			}
		}
		_ = writeFileAtomic(path, data, 0o755)
	}
}

// verifyAsarIntegrity re-reads Info.plist + Framework slot and checks they
// match the new asar header hash. Mismatch = Electron refuses/crashes at
// launch, so callers must treat it as failure, never success.
func (e *Engine) verifyAsarIntegrity(res, newHash string) error {
	plistPath := claudeInfoPlistPath(res)
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return fmt.Errorf("完整性校验读 Info.plist 失败：%w", err)
	}
	integ := parseIntegrityDict(data)
	if integ == nil {
		if bytes.Contains(data, []byte(newHash)) {
			return nil
		}
		return fmt.Errorf("完整性校验未通过：Info.plist 无新 asar 头哈希，Claude 可能无法启动")
	}
	found := false
	for _, v := range integ {
		if v[1] == newHash {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("完整性校验未通过：ElectronAsarIntegrity 未指向新 asar，Claude 可能无法启动")
	}
	fw, err := os.ReadFile(claudeFrameworkPath(res))
	if err != nil {
		return nil
	}
	expected := integrityDictDigest(integ)
	for start := 0; ; {
		idx := bytes.Index(fw[start:], integrityDigestSentinel)
		if idx < 0 {
			break
		}
		slot := start + idx + len(integrityDigestSentinel)
		if slot+34 <= len(fw) && fw[slot] == 1 {
			if !bytes.Equal(fw[slot+2:slot+34], expected) {
				return fmt.Errorf("完整性校验未通过：Electron Framework 摘要槽与 Info.plist 不一致，Claude 可能无法启动")
			}
		}
		start = start + idx + 1
	}
	e.claudeZhLog("asar integrity verified: plist + framework slot match new header")
	return nil
}
