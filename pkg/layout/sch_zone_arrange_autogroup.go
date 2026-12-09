package layout

// sch_zone_arrange_autogroup.go — `sch zone-arrange --auto-group`:给还没入区的
// 器件按核心器件自动分组,让任何一页都能出完整方案。
//
//   - 已登记的功能区原样保留,自动分组只处理区外器件;
//   - 核心器件与 PCB 布局同一条规则(isSchCorePart ← apMainPrefixes),连接器各自成组;
//   - 外围器件按**连接**归属,不看距离;只接电源/地的才按最近;
//   - 没有核心器件可归的,互相连着的成一个散件组,孤立单件自己一组。
//
// 纯读、纯函数:结果只进规划输出(origin=auto),不登记、不写画布。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
)

const (
	zoneArrangeGroupsSchema = "easyeda.sch.zone-arrange-groups/v1"
	zaOriginAuto            = "auto"
	zaCoreMainPins          = 8 // 与 defaultAutoPlaceOptions().mainPins 同值
)

// zoneArrangeGroups is the --groups file: what the person changed in the
// preview, bound to the page version it was made on.
type zoneArrangeGroups struct {
	Schema             string `json:"schema,omitempty"`
	PageSemanticSha256 string `json:"pageSemanticSha256"`
	// Groups: 外围器件位号 → 核心器件位号;null = 不归任何核心器件。
	Groups map[string]*string `json:"groups,omitempty"`
	// Cores: 人指定为核心器件的位号(自己成一组)。
	Cores []string `json:"cores,omitempty"`
}

func readZoneArrangeGroups(path string) (*zoneArrangeGroups, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read --groups: %w", err)
	}
	var g zoneArrangeGroups
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&g); err != nil {
		return nil, fmt.Errorf("parse --groups: %w", err)
	}
	if g.Schema != "" && g.Schema != zoneArrangeGroupsSchema {
		return nil, fmt.Errorf("--groups schema %q is not %s", g.Schema, zoneArrangeGroupsSchema)
	}
	if g.PageSemanticSha256 == "" {
		return nil, fmt.Errorf("--groups needs pageSemanticSha256 (from a previous `zone-arrange --json`)")
	}
	return &g, nil
}

// zaAutoReq 是一次规划的自动分组请求。
type zaAutoReq struct {
	On     bool
	Groups *zoneArrangeGroups
}

// zaGroupMeta 是一个自动组的来源信息(进规划输出)。
type zaGroupMeta struct {
	Core string // 核心器件位号;散件组为空
}

// isSchCorePart:与 PCB 侧 isMain 同一条规则,外加连接器各自成组。
func isSchCorePart(desig string, pins int) bool {
	if connectorDesRe.MatchString(desig) {
		return true
	}
	if pins >= zaCoreMainPins {
		return true
	}
	return apMainPrefixes[apDesPrefix(desig)] && pins >= apMainPrefixMinPins
}

// zaPart 是分组用的一件区外器件。
type zaPart struct {
	desig  string
	cx, cy float64
	pins   int
	signal map[string]bool // 信号网络键
	all    map[string]bool // 全部网络键(含电源)
}

// zaPinNetKeyIndexed 是 zaPinNetKey 的空间索引版本(O(1) 均摊查询)。
func zaPinNetKeyIndexed(p layoutPin, attachIdx *tidyAttachIndex, rootNet map[int]string, rootConflict map[int]bool) (key string, power, ok bool) {
	m, hasM, onWire := attachIdx.lookup(p.X, p.Y)
	if !onWire {
		return "", false, false
	}
	if hasM && strings.TrimSpace(m.Net) != "" {
		return "N:" + m.Net, m.ComponentType == "netflag", true
	}
	root := -1
	attachIdx.forEachTouchingWire(p.X, p.Y, func(wi int) {
		r := attachIdx.roots[wi]
		if root < 0 || r < root {
			root = r
		}
	})
	if root >= 0 && !rootConflict[root] {
		if n := rootNet[root]; n != "" {
			cls := tidyNetClass(n)
			return "N:" + n, cls == "power" || cls == "ground", true
		}
	}
	return fmt.Sprintf("T:%d", root), false, true
}

// zaPinNetKey 给一只引脚的网络键:树上有标记用网名(同名标记跨树即同网),
// 其次读导线自身网名(EasyEDA Pro 常见线标 `wire.net` / 引脚网名,跳过 `$` 临时网),
// 否则用导线树根(普通无名导线直连)。power = 电源旗(netflag)或电源/地网络名。
func zaPinNetKey(p layoutPin, wires []schGroupWire, roots []int, markers []layoutComp) (key string, power, ok bool) {
	m, hasM, onWire := tidyPinAttachment(p.X, p.Y, wires, roots, markers)
	if !onWire {
		return "", false, false
	}
	if hasM && strings.TrimSpace(m.Net) != "" {
		return "N:" + m.Net, m.ComponentType == "netflag", true
	}
	root := -1
	for i, w := range wires {
		if w.hasPoint(p.X, p.Y, schGroupEps) && (root < 0 || roots[i] < root) {
			root = roots[i]
		}
	}
	// Check EasyEDA Pro wire-level net labels on this connected wire tree.
	wireNet, conflict := "", false
	for i, w := range wires {
		if roots[i] != root {
			continue
		}
		if n := strings.TrimSpace(w.Net); zaWireNetNamed(n) {
			if wireNet == "" {
				wireNet = n
			} else if wireNet != n {
				conflict = true
			}
		}
	}
	if !conflict && wireNet != "" {
		cls := tidyNetClass(wireNet)
		return "N:" + wireNet, cls == "power" || cls == "ground", true
	}
	return fmt.Sprintf("T:%d", root), false, true
}

// zaAutoGroup 把区外器件分组,返回「已登记 + 自动组」的认领表与自动组的来源。
// 入参的 zones 不被修改。req 为 nil 时全自动;哈希绑定由调用方先核过。
func zaAutoGroup(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	req *zoneArrangeGroups) (map[string]*schZoneClaim, map[string]zaGroupMeta, error) {

	claimed := map[string]bool{}
	out := map[string]*schZoneClaim{}
	for name, zc := range zones {
		out[name] = zc
		if zc == nil {
			continue
		}
		for _, d := range zc.Parts {
			claimed[strings.ToUpper(d)] = true
		}
	}
	roots := tidyWireRoots(wires)
	var markers []layoutComp
	for _, c := range comps {
		if isSchMarker(c.ComponentType) {
			markers = append(markers, c)
		}
	}
	attachIdx := newTidyAttachIndex(wires, roots, markers)
	rootNet := map[int]string{}
	rootConflict := map[int]bool{}
	for i, w := range wires {
		r := roots[i]
		if n := strings.TrimSpace(w.Net); zaWireNetNamed(n) {
			if prev, exists := rootNet[r]; !exists {
				rootNet[r] = n
			} else if prev != n {
				rootConflict[r] = true
			}
		}
	}
	var parts []*zaPart
	byDesig := map[string]*zaPart{}
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" {
			continue
		}
		d := strings.ToUpper(label(c))
		if claimed[d] || byDesig[d] != nil {
			continue
		}
		p := &zaPart{desig: d, pins: len(c.Pins), signal: map[string]bool{}, all: map[string]bool{}}
		if c.BBox != nil {
			p.cx, p.cy = bboxCenter(*c.BBox)
		} else {
			p.cx, p.cy = c.X, c.Y
		}
		for _, pin := range c.Pins {
			key, power, ok := zaPinNetKeyIndexed(pin, attachIdx, rootNet, rootConflict)
			if !ok {
				continue
			}
			p.all[key] = true
			if !power {
				p.signal[key] = true
			}
		}
		parts = append(parts, p)
		byDesig[d] = p
	}
	sort.SliceStable(parts, func(a, b int) bool { return simDesLess(parts[a].desig, parts[b].desig) })

	// 核心器件:规则 + 人指定。
	isCore := map[string]bool{}
	for _, p := range parts {
		if isSchCorePart(p.desig, p.pins) {
			isCore[p.desig] = true
		}
	}
	forced := map[string]string{} // 外围 → 核心
	detached := map[string]bool{} // 人指定不归任何核心
	if req != nil {
		for _, d := range req.Cores {
			u := strings.ToUpper(strings.TrimSpace(d))
			if byDesig[u] == nil {
				return nil, nil, fmt.Errorf("--groups 指定的核心器件 %q 不在本页的区外器件里", d)
			}
			isCore[u] = true
		}
		for d, to := range req.Groups {
			u := strings.ToUpper(strings.TrimSpace(d))
			if byDesig[u] == nil {
				return nil, nil, fmt.Errorf("--groups 里的器件 %q 不在本页的区外器件里", d)
			}
			if isCore[u] {
				return nil, nil, fmt.Errorf("--groups 不能给核心器件 %q 指定归属", d)
			}
			if to == nil {
				detached[u] = true
				continue
			}
			t := strings.ToUpper(strings.TrimSpace(*to))
			if !isCore[t] {
				return nil, nil, fmt.Errorf("--groups 把 %q 归给 %q,但它不是本页区外的核心器件", d, *to)
			}
			forced[u] = t
		}
	}
	var cores []*zaPart
	for _, p := range parts {
		if isCore[p.desig] {
			cores = append(cores, p)
		}
	}
	better := func(a, b *zaPart) bool { // 引脚多者优先,平局按位号
		if a.pins != b.pins {
			return a.pins > b.pins
		}
		return simDesLess(a.desig, b.desig)
	}

	// 识别大规模同前缀 2 脚阵列块(如 128 颗 LED 矩阵 / 按键矩阵):
	// 同前缀、非核心、2 脚且互连形成 ≥16 件连通块时，保持独立阵列区而不被吸入单颗驱动 IC。
	arrayPart := map[string]bool{}
	{
		byPref := map[string][]*zaPart{}
		for _, p := range parts {
			if !isCore[p.desig] && forced[p.desig] == "" && !detached[p.desig] && p.pins == 2 {
				pref := apDesPrefix(p.desig)
				if pref != "" {
					byPref[pref] = append(byPref[pref], p)
				}
			}
		}
		for _, grp := range byPref {
			if len(grp) < 16 {
				continue
			}
			// Union-find by shared signal nets within this same-prefix group.
			uf := make([]int, len(grp))
			for i := range uf {
				uf[i] = i
			}
			var ufind func(int) int
			ufind = func(i int) int {
				for uf[i] != i {
					uf[i] = uf[uf[i]]
					i = uf[i]
				}
				return i
			}
			netFirst := map[string]int{}
			for i, p := range grp {
				for k := range p.signal {
					if prev, ok := netFirst[k]; ok {
						a, b := ufind(prev), ufind(i)
						if a != b {
							if a < b {
								uf[b] = a
							} else {
								uf[a] = b
							}
						}
					} else {
						netFirst[k] = i
					}
				}
			}
			counts := map[int]int{}
			for i := range grp {
				counts[ufind(i)]++
			}
			for i, p := range grp {
				if counts[ufind(i)] >= 16 {
					arrayPart[p.desig] = true
				}
			}
		}
	}

	owner := map[string]string{}
	for d, t := range forced {
		owner[d] = t
	}
	free := func(p *zaPart) bool {
		return !isCore[p.desig] && owner[p.desig] == "" && !detached[p.desig] && !arrayPart[p.desig]
	}
	shares := func(a, b map[string]bool) int {
		n := 0
		for k := range a {
			if b[k] {
				n++
			}
		}
		return n
	}
	// ① 信号网络直接连到核心器件。
	for _, p := range parts {
		if !free(p) {
			continue
		}
		var best *zaPart
		for _, c := range cores {
			if shares(p.signal, c.signal) > 0 && (best == nil || better(c, best)) {
				best = c
			}
		}
		if best != nil {
			owner[p.desig] = best.desig
		}
	}
	// ② 经另一个已归属的外围器件串过去(限流电阻后面的 LED 之类),传播到不动点。
	for changed := true; changed; {
		changed = false
		for _, p := range parts {
			if !free(p) {
				continue
			}
			var best *zaPart
			for _, q := range parts {
				o := owner[q.desig]
				if o == "" || shares(p.signal, q.signal) == 0 {
					continue
				}
				if c := byDesig[o]; best == nil || better(c, best) {
					best = c
				}
			}
			if best != nil {
				owner[p.desig] = best.desig
				changed = true
			}
		}
	}
	// ③ 只接电源/地:共用网络最多的核心器件,平局取最近。
	for _, p := range parts {
		if !free(p) || len(p.signal) > 0 {
			continue
		}
		var best *zaPart
		bestN, bestD := 0, math.Inf(1)
		for _, c := range cores {
			n := shares(p.all, c.all)
			if n == 0 {
				continue
			}
			d := math.Hypot(p.cx-c.cx, p.cy-c.cy)
			if n > bestN || (n == bestN && d < bestD-1e-9) {
				best, bestN, bestD = c, n, d
			}
		}
		if best != nil {
			owner[p.desig] = best.desig
		}
	}

	meta := map[string]zaGroupMeta{}
	name := func(base string) string {
		n := base
		for i := 2; ; i++ {
			if _, taken := out[n]; !taken {
				return n
			}
			n = fmt.Sprintf("%s_%d", base, i)
		}
	}
	add := func(base, core string, members []string) {
		sort.Strings(members)
		n := name(base)
		out[n] = &schZoneClaim{Zone: n, Parts: members}
		meta[n] = zaGroupMeta{Core: core}
	}
	for _, c := range cores {
		members := []string{c.desig}
		for _, p := range parts {
			if owner[p.desig] == c.desig {
				members = append(members, p.desig)
			}
		}
		add("auto_"+c.desig, c.desig, members)
	}
	// ④ 散件:按共用信号网络连成块;人指定「不归任何核心」的各自成组。
	var loose []*zaPart
	for _, p := range parts {
		if !isCore[p.desig] && owner[p.desig] == "" {
			loose = append(loose, p)
		}
	}
	comp := make([]int, len(loose))
	for i := range comp {
		comp[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for comp[i] != i {
			comp[i] = comp[comp[i]]
			i = comp[i]
		}
		return i
	}
	for i := range loose {
		for j := i + 1; j < len(loose); j++ {
			if detached[loose[i].desig] || detached[loose[j].desig] {
				continue
			}
			if shares(loose[i].signal, loose[j].signal) > 0 {
				a, b := find(i), find(j)
				if a != b {
					if a < b {
						comp[b] = a
					} else {
						comp[a] = b
					}
				}
			}
		}
	}
	blocks := map[int][]string{}
	var order []int
	for i, p := range loose {
		r := find(i)
		if _, seen := blocks[r]; !seen {
			order = append(order, r)
		}
		blocks[r] = append(blocks[r], p.desig)
	}
	var singletons []string
	for _, r := range order {
		blk := blocks[r]
		if len(blk) == 1 && !detached[blk[0]] {
			singletons = append(singletons, blk[0])
			continue
		}
		prefix := "auto_misc_"
		if arrayPart[loose[r].desig] {
			prefix = "auto_array_"
		}
		add(prefix+loose[r].desig, "", blk)
	}
	if len(singletons) == 1 {
		add("auto_misc_"+singletons[0], "", singletons)
	} else if len(singletons) >= 2 {
		add("auto_misc_passives", "", singletons)
	}
	return out, meta, nil
}
