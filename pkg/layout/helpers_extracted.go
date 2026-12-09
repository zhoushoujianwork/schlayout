package layout

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// layoutBBox is a component's rendered extent in native EasyEDA schematic
// canvas units (0.01 inch, y-up).
type layoutBBox struct {
	MinX float64 `json:"minX"`
	MinY float64 `json:"minY"`
	MaxX float64 `json:"maxX"`
	MaxY float64 `json:"maxY"`
}

func (b layoutBBox) centre() (float64, float64) { return (b.MinX + b.MaxX) / 2, (b.MinY + b.MaxY) / 2 }

// (unused but available for a future `audit since <duration>` subcommand)
var _ = time.Now

func snap5(v float64) float64 { return math.Round(v/5) * 5 }

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// keepout is one named, normalized exclusion rectangle planners must avoid.
type keepout struct {
	Name string      `json:"name"`
	BBox *layoutBBox `json:"bbox"`
	Hard bool        `json:"hard"`
}

type partitionOpts struct {
	Margin    float64
	Gutter    float64
	TitleBand float64
	// NoteBand 是分区**底部**留给电路说明的一条带。顶上有标题带,底下就该有说明带 ——
	// 否则说明只能挤在器件缝里,挤不下就掉到框外(实测:自动落点退到框下方 y=215,
	// 用户一眼看出「说明跑到框外面了」)。版式是:区名左上、说明左下,**都在框内**。
	NoteBand float64
}

// inflatedTitleKeepout grows the estimated keep-out by titleBlockSafety on every
// side — the shared basis for the partition lift AND the validator.
func inflatedTitleKeepout(keepout *layoutBBox) *layoutBBox {
	if keepout == nil {
		return nil
	}
	return &layoutBBox{
		MinX: keepout.MinX - titleBlockSafety, MinY: keepout.MinY - titleBlockSafety,
		MaxX: keepout.MaxX + titleBlockSafety, MaxY: keepout.MaxY + titleBlockSafety,
	}
}

// tidyDesignatorLess 位号自然序:前缀字母段字典序,同前缀按数字。
func tidyDesignatorLess(a, b string) bool {
	pa, pb := designatorPrefix(a), designatorPrefix(b)
	if !strings.EqualFold(pa, pb) {
		return strings.ToUpper(pa) < strings.ToUpper(pb)
	}
	na, ea := strconv.Atoi(a[len(pa):])
	nb, eb := strconv.Atoi(b[len(pb):])
	if ea == nil && eb == nil {
		return na < nb
	}
	return strings.ToUpper(a) < strings.ToUpper(b)
}

type partitionPlan struct {
	Sheet      layoutBBox          `json:"sheet"`
	Keepout    *layoutBBox         `json:"keepout,omitempty"`
	Partitions []partitionRect     `json:"partitions"`
	Validation partitionValidation `json:"validation"`
	// Capacity 回答「这一页是不是根本装不下」——与「摆得不好」是两种病,
	// 修法完全不同(收敛/拆页 vs 挪一挪)。见 sch_zone_capacity.go。
	Capacity schZoneCapacity `json:"capacity"`
	// LabelScopeDegraded:模块 bbox 的「标签范围」口径不可信 —— 标签入框是硬约束
	// (用户裁定),降级必须可见,漏掉的旗恰恰是判据看不见的那种。
	//
	// **没有 omitempty 是有意的**:2026-08-20 查三份真机 JSON 快照,这个字段一次
	// 都没出现过(值为 false 就被 omitempty 抹掉),于是「降级信号」在输出里根本
	// 不存在,等于哑的。降级标志必须**恒定出现**,读的人才能区分「没降级」与
	// 「这版没有这个字段」。
	LabelScopeDegraded bool `json:"labelScopeDegraded"`
	// LabelScope 是同一件事的可归因版本:降不降级、为什么降、涉及哪些位号。
	LabelScope schZoneLabelScope `json:"labelScope"`
	// SheetAssumed:页上没有图框图元,按 A4-only 域界假定 1170×825 规划
	// (图框需人工在 UI 重放;见 schSheetOrA4)。
	SheetAssumed bool `json:"sheetAssumed,omitempty"`
	// FrameGap is the clear space required between two partition frames
	// (partitionOpts.Gutter). Frames that share an edge stop reading as separate
	// modules — the dashed frame loses its point (user, 2026-10-17).
	FrameGap float64 `json:"frameGap,omitempty"`
}

// partitionRect is one planned partition: the rectangle, its title band, and the
// modules assigned to it.
type partitionRect struct {
	Modules   []string   `json:"modules"`
	BBox      layoutBBox `json:"bbox"`
	TitleBBox layoutBBox `json:"titleBBox"`
	// NoteBBox 是框内**底部**留给电路说明的一条带(区名在顶、说明在底,都在框内)。
	// 带只在框底 —— 装不下是 blocked,不是翻到框顶(设计正本第 2/8 条)。
	NoteBBox layoutBBox `json:"noteBBox"`
	// NotePins 是这条带钉住的器件区下沿,见 zoneNotePins。
	NotePins zoneNotePins `json:"notePins"`
	// NoteAnchor / NoteFits 是**求解器**(reserveZoneNoteArea)算出的落点,由
	// planner 原样落进计划。`sch check` 的 note-outside-zone 处方直接念它 ——
	// 处方与落点结构上不可能分家。此前 check 自己按「带底 + 内缩」重算一遍、
	// 且**只判框/带包含,不判占用与图签禁区**,于是同一次交互里出现过
	// 「note 说装不下 / check 说已为它留好位置 --x 275 --y 162.5」的当面打架
	// (2026-08-20 真机,该坐标其实压在图签上)。
	NoteAnchor [2]float64 `json:"noteAnchor,omitempty"`
	NoteFits   bool       `json:"noteFits,omitempty"`
	// BaseBBox 是**为说明扩边之前**的框。扩边界(不许越过哪个邻框)必须钉在基础
	// 框上:`sch note` 看到的是「本区还没登记说明」的计划,planner 重算时看到的是
	// 「已登记」的计划,两边只有都拿基础框当邻居,算出的扩边界才逐字段相同。
	BaseBBox layoutBBox `json:"baseBBox"`
	// ContentBBox 是这一区的**内容**(成员 L1 虚拟组体积的并集),即框里那块一寸
	// 不让的地方。它让「框重叠」这件事可以被分成两种病:内容真交叠(只能挪件)
	// 与只是版式预留互相顶住(边距可让)。判据据此开出完全不同的方子。
	ContentBBox layoutBBox `json:"contentBBox"`
	// Tightened:这一区为了给邻区让路,已经把边距让掉了一部分(收紧到 floor 之前
	// 那一段)。**降级/让步必须可见**(本仓纪律):框比标准版式窄一圈是有原因的,
	// 读的人得能看出来是让给了谁,而不是以为算式漂了。
	Tightened bool `json:"tightened,omitempty"`
}

// contentRect 返回这一区的内容 bbox(老计划/手写 fixture 没填时回退 BBox ——
// 那等价于「整框都算内容」,即最保守的一档:不会把真交叠说成边距顶住)。
func (p partitionRect) contentRect() layoutBBox {
	if (p.ContentBBox == layoutBBox{}) {
		return p.BBox
	}
	return p.ContentBBox
}

// baseRect 返回扩边前的框(老数据/手写测试没填 BaseBBox 时回退 BBox)。
func (p partitionRect) baseRect() layoutBBox {
	if (p.BaseBBox == layoutBBox{}) {
		return p.BBox
	}
	return p.BaseBBox
}

// notePins 返回这一区的说明带钉边。老计划/手写 fixture 没填 NotePins 时回退到
// 「带顶 = NoteBBox.MaxY」—— 与带的定义(zoneNoteBand)自洽。
func (p partitionRect) notePins() zoneNotePins {
	if (p.NotePins == zoneNotePins{}) {
		return zoneNotePins{Bottom: p.NoteBBox.MaxY}
	}
	return p.NotePins
}

// partitionValidation counts every way a plan can be wrong (all should be 0).
type partitionValidation struct {
	SheetOverflow     int `json:"sheetOverflow"`
	PartitionOverlap  int `json:"partitionOverlap"`
	TitleBlockHits    int `json:"titleBlockHits"`
	ModuleOutsideZone int `json:"moduleOutsideZone"`
	LabelCollisions   int `json:"labelCollisions"`
	// SheetMarginHits counts frame edges that hug the sheet border closer than
	// sheetEdgeMinGap — a frame flush against the printed sheet frame reads as a
	// confusing double line (live feedback 2026-08-11).
	SheetMarginHits int `json:"sheetMarginHits"`
	// ModuleOutsideDetail 逐条说出**是谁**探出了框、超了多少、往哪个方向 ——
	// 判据的价值不在报数,在给出能执行的下一步(两把尺那条复发病的另一半)。
	ModuleOutsideDetail []string `json:"moduleOutsideDetail,omitempty"`
	// PartitionOverlapDetail / TitleBlockDetail 是同一条纪律对另外两项的补齐
	// (2026-08-24):真机上 `zone-draw` 只报得出 "PartitionOverlap:3 TitleBlockHits:1",
	// 出路一句笼统的「跑 zone-arrange --apply」—— 那是整页重排,重、有风险、还可能
	// blocked,于是交付被自己卡死。正本第 8 条要的是 blocked **报出是谁、每条边
	// 各卡在哪**,所以这里逐对/逐区给出:谁顶谁、重叠多少、以及一条能直接抄去跑的
	// 最小挪动命令。
	PartitionOverlapDetail []string `json:"partitionOverlapDetail,omitempty"`
	TitleBlockDetail       []string `json:"titleBlockDetail,omitempty"`
	// LabelCollisionDetail 是同一条纪律的最后一块(2026-08-26):其余五项都有
	// Detail,唯独它只报一个数。真机 MCU_CORE 卡在 labelCollisions=1 上 ——
	// `zone-draw` 因它拒绝画框,而 `zone-plan` 说不出是**哪个区的标题压了哪个器件**,
	// 只能靠反复改字号试。拦得住却不告诉人拦在哪,等于没拦。
	LabelCollisionDetail []string `json:"labelCollisionDetail,omitempty"`
}

// counters 是六项计数的稳定短摘要。错误文案用它而不是 %+v:自从 validation 带上
// 逐条明细,%+v 会把明细在同一行里再抖一遍(明细本来就单独逐行打)。
func (v partitionValidation) counters() string {
	return fmt.Sprintf("{SheetOverflow:%d PartitionOverlap:%d TitleBlockHits:%d ModuleOutsideZone:%d LabelCollisions:%d SheetMarginHits:%d}",
		v.SheetOverflow, v.PartitionOverlap, v.TitleBlockHits, v.ModuleOutsideZone, v.LabelCollisions, v.SheetMarginHits)
}

func (v partitionValidation) clean() bool {
	return v.SheetOverflow == 0 && v.PartitionOverlap == 0 && v.TitleBlockHits == 0 &&
		v.ModuleOutsideZone == 0 && v.LabelCollisions == 0 && v.SheetMarginHits == 0
}

func validatePartitions(plan partitionPlan, modules []partitionModule, keepout *layoutBBox) partitionValidation {
	return validatePartitionsWithJudge(plan, modules, keepout, nil)
}

// connectorDesRe matches board-edge connector designators (J1, CN2, CON3, USB1,
// SIM1, BAT1…) so the planner can leave them for `place-constrained` instead of
// dragging them toward a chip by their global GND pad. Prefixes are the EDA-wide
// convention for connectors/plugs; USB/SIM/BAT cover the common edge parts.
var connectorDesRe = regexp.MustCompile(`(?i)^(?:J|CN|CON|USB|SIM|BAT)\d`)

// apMainPrefixes are the designator prefixes of IC-style parts that are mains
// from apMainPrefixMinPins distinct pins on, whatever mainPins says.
var apMainPrefixes = map[string]bool{"U": true, "IC": true, "VR": true, "REG": true, "PS": true}

func apDesPrefix(des string) string {
	des = strings.ToUpper(strings.TrimSpace(des))
	end := 0
	for end < len(des) && des[end] >= 'A' && des[end] <= 'Z' {
		end++
	}
	return des[:end]
}

const apMainPrefixMinPins = 3

// layoutPin is one pin's number + coordinate in native EasyEDA schematic canvas
// units (0.01 inch, y-up). Used by the pin-coincidence check: two pins from
// DIFFERENT components landing on the same point is an implicit short (any
// wire/stub through that point ties the two nets) that bbox-only overlap
// detection cannot see. See issue #63.
type layoutPin struct {
	Number string
	X      float64
	Y      float64
}

// schGroupWire is one wire polyline with its live primitiveId (pulled via the
// debug.exec_js hatch — the components.list `wires` payload carries segments
// but drops the primitiveId, and group-move must name the wire to move it).
type schGroupWire struct {
	ID               string
	Points           []float64    // legacy continuous vertices x0,y0,x1,y1,…
	ObservedSegments [][4]float64 // official flat-segments: each record is independent
	// Net is the wire's own net name as the host reports it ("" when the read
	// has none). Not part of the page hash (zoneArrangeSceneHash clears it).
	Net string `json:",omitempty"`
}

// hasPoint reports whether the point lies on the wire. The host encodes a wire
// as independent [x0,y0,x1,y1] records (ObservedSegments); reading that flat
// list as one continuous polyline invents a connector from each record's end to
// the next record's start, and a point on such a connector — or another wire
// touching it — was taken for a connection (live ceshi P1, 2026-12-03: the +3V3
// and GND trees came out as one tree, so every pin on either was planned onto
// one net). Points alone is used only for a wire that carries no records.
func (w schGroupWire) hasPoint(px, py, eps float64) bool {
	if len(w.ObservedSegments) == 0 {
		return pointOnPolyline(px, py, w.Points, eps)
	}
	for _, s := range w.ObservedSegments {
		if pointOnSegment(px, py, s[0], s[1], s[2], s[3], eps) {
			return true
		}
	}
	return false
}

// layoutComp is the minimal per-component shape layout-lint reasons about.
type layoutComp struct {
	ID            string
	Designator    string
	ComponentType string // "part" | "sheet" | "netflag" | "netport" | … (from the connector)
	// Net is the marker's net name (netflag/netport/netlabel carry it). Used by the
	// duplicate-net-marker rule to avoid merging two same-anchor markers of DIFFERENT
	// nets. See issue #146.
	Net string
	// X, Y is the component anchor (for a marker, its connection anchor). The
	// duplicate-net-marker rule quantizes this so coincident markers hash together
	// even with sub-unit float drift, without depending on a bbox (present on the
	// active page only). See issue #146.
	X, Y            float64
	AnchorAvailable bool // both x/y were present, numeric, and finite
	// Rotation is the stored primitive rotation when the connector reported one
	// (markers carry it; the reversed-net-flag rule reads it against the
	// orientation truth table). Nil when absent/non-numeric.
	Rotation       *float64
	BBox           *layoutBBox
	Pins           []layoutPin
	PinsAvailable  bool // true when the connector confirmed the pins read succeeded
	PinsProofKnown bool // true only for the explicit pinsAvailable connector contract
	// NetlistAvailable is the connector's explicit answer to "was the netlist that
	// every pin's `net` comes from actually fetched and parsed?".
	//
	// The two flags above prove pin GEOMETRY only. A muted netlist export leaves
	// every pin's `net` null while `pinsAvailable` stays true (the pin API did
	// succeed), so without this flag a caller cannot tell "this pin has no net" from
	// "no net could be read" — and `net: null` on every pin reads as a statement
	// about the design. Nil means the connector did not report it (builds before
	// this field existed), which callers must treat as "not proven", not as "fine".
	NetlistAvailable *bool
	GeometryErrors   []string
}

type tidyAttachIndex struct {
	wires      []schGroupWire
	roots      []int
	markers    []layoutComp
	cell       float64
	grid       map[[2]int][]int
	bestByRoot map[int]int // wire root -> best marker index in markers
}

func tidyMarkerRank(t string) int {
	switch t {
	case "netport":
		return 0
	case "netflag":
		return 1
	case "netlabel":
		return 2
	}
	return 3
}

func wireSegBBox(w schGroupWire) (minX, minY, maxX, maxY float64, ok bool) {
	if len(w.ObservedSegments) > 0 {
		s0 := w.ObservedSegments[0]
		minX, maxX = minF(s0[0], s0[2]), maxF(s0[0], s0[2])
		minY, maxY = minF(s0[1], s0[3]), maxF(s0[1], s0[3])
		for _, s := range w.ObservedSegments[1:] {
			minX = minF(minX, minF(s[0], s[2]))
			maxX = maxF(maxX, maxF(s[0], s[2]))
			minY = minF(minY, minF(s[1], s[3]))
			maxY = maxF(maxY, maxF(s[1], s[3]))
		}
		return minX, minY, maxX, maxY, true
	}
	if len(w.Points) >= 2 {
		minX, maxX = w.Points[0], w.Points[0]
		minY, maxY = w.Points[1], w.Points[1]
		for i := 2; i+1 < len(w.Points); i += 2 {
			minX = minF(minX, w.Points[i])
			maxX = maxF(maxX, w.Points[i])
			minY = minF(minY, w.Points[i+1])
			maxY = maxF(maxY, w.Points[i+1])
		}
		return minX, minY, maxX, maxY, true
	}
	return 0, 0, 0, 0, false
}

func newTidyAttachIndex(wires []schGroupWire, roots []int, markers []layoutComp) *tidyAttachIndex {
	const cell = 60.0
	idx := &tidyAttachIndex{
		wires:      wires,
		roots:      roots,
		markers:    markers,
		cell:       cell,
		grid:       make(map[[2]int][]int, len(wires)*2),
		bestByRoot: make(map[int]int, len(markers)),
	}
	for i, w := range wires {
		minX, minY, maxX, maxY, ok := wireSegBBox(w)
		if !ok {
			continue
		}
		gx0 := int(math.Floor((minX - schGroupEps) / cell))
		gx1 := int(math.Floor((maxX + schGroupEps) / cell))
		gy0 := int(math.Floor((minY - schGroupEps) / cell))
		gy1 := int(math.Floor((maxY + schGroupEps) / cell))
		// Cap span for giant wires to avoid huge grid fanout (fallback scans still covered via cell).
		if (gx1-gx0+1)*(gy1-gy0+1) > 400 {
			idx.grid[[2]int{math.MinInt32, math.MinInt32}] = append(idx.grid[[2]int{math.MinInt32, math.MinInt32}], i)
			continue
		}
		for gx := gx0; gx <= gx1; gx++ {
			for gy := gy0; gy <= gy1; gy++ {
				k := [2]int{gx, gy}
				idx.grid[k] = append(idx.grid[k], i)
			}
		}
	}
	for mi := range markers {
		m := &markers[mi]
		if !m.AnchorAvailable {
			continue
		}
		mr := tidyMarkerRank(m.ComponentType)
		idx.forEachTouchingWire(m.X, m.Y, func(wi int) {
			r := roots[wi]
			prev, exists := idx.bestByRoot[r]
			if !exists || mr < tidyMarkerRank(markers[prev].ComponentType) {
				idx.bestByRoot[r] = mi
			}
		})
	}
	return idx
}

func (idx *tidyAttachIndex) forEachTouchingWire(px, py float64, fn func(wi int)) {
	gx := int(math.Floor(px / idx.cell))
	gy := int(math.Floor(py / idx.cell))
	for _, wi := range idx.grid[[2]int{gx, gy}] {
		if idx.wires[wi].hasPoint(px, py, schGroupEps) {
			fn(wi)
		}
	}
	for _, wi := range idx.grid[[2]int{math.MinInt32, math.MinInt32}] {
		if idx.wires[wi].hasPoint(px, py, schGroupEps) {
			fn(wi)
		}
	}
}

func (idx *tidyAttachIndex) lookup(pinX, pinY float64) (layoutComp, bool, bool) {
	onWire := false
	best := -1
	bestRank := 99
	idx.forEachTouchingWire(pinX, pinY, func(wi int) {
		onWire = true
		if mi, ok := idx.bestByRoot[idx.roots[wi]]; ok {
			rk := tidyMarkerRank(idx.markers[mi].ComponentType)
			if best < 0 || rk < bestRank || (rk == bestRank && mi < best) {
				best = mi
				bestRank = rk
			}
		}
	})
	if !onWire {
		return layoutComp{}, false, false
	}
	if best < 0 {
		return layoutComp{}, false, true
	}
	return idx.markers[best], true, true
}

// tidyPinAttachment 找一个 pin 的现有旗连接:pin → 所在 wire 树 → 树上锚着的
// net 标记。netflag 必须经真实导线相连(压坐标不算连接),所以只认树上的锚。
// 同树多标记时 netport 优先(它决定 signal-row 分类),再 netflag,再 netlabel。
// 第三返回值 onWire:pin 落在某根导线上(即使树上无任何标记)—— 普通导线连接
// 也是连接,不返回它就会被折叠成「未连接」而在 tidy 搬移时被静默扯断(铁则5)。
func tidyPinAttachment(pinX, pinY float64, wires []schGroupWire, roots []int, markers []layoutComp) (layoutComp, bool, bool) {
	touched := map[int]bool{}
	for i, w := range wires {
		if w.hasPoint(pinX, pinY, schGroupEps) {
			touched[roots[i]] = true
		}
	}
	if len(touched) == 0 {
		return layoutComp{}, false, false
	}
	best := -1
	for mi := range markers {
		m := &markers[mi]
		if !m.AnchorAvailable {
			continue
		}
		for i, w := range wires {
			if !touched[roots[i]] {
				continue
			}
			if w.hasPoint(m.X, m.Y, schGroupEps) {
				if best < 0 || tidyMarkerRank(m.ComponentType) < tidyMarkerRank(markers[best].ComponentType) {
					best = mi
				}
				break
			}
		}
	}
	if best < 0 {
		return layoutComp{}, false, true
	}
	return markers[best], true, true
}

// schGroupEps is the coincidence tolerance in native canvas units (0.01 inch).
// Wire endpoints / pins / flag anchors sit on the 5-unit grid; 0.5 absorbs
// float tails without ever bridging distinct grid points.
const schGroupEps = 0.5

type schZoneClaim struct {
	Zone    string   `json:"zone"`
	Page    string   `json:"page,omitempty"`
	Parts   []string `json:"parts"`
	At      string   `json:"at"`
	Note    string   `json:"note,omitempty"`
	NoteIDs []string `json:"noteIds,omitempty"`
}

// tidyWireRoots 对全页 wires 做一次共点 union-find(与 expandGroupAttachments
// 同一 eps 语义),返回每根 wire 的树根编号 —— pin↔标记的归属都按树判。
func tidyWireRoots(wires []schGroupWire) []int {
	n := len(wires)
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if wiresTouch(wires[i], wires[j], schGroupEps) {
				parent[find(i)] = find(j)
			}
		}
	}
	roots := make([]int, n)
	for i := range roots {
		roots[i] = find(i)
	}
	return roots
}

// schMarkerTypes are the connector componentType values for net markers.
func isSchMarker(t string) bool {
	switch t {
	case "netflag", "netport", "netlabel", "short_symbol":
		return true
	}
	return false
}

// label picks the most identifying name. A freshly placed part carries an
// UNASSIGNED designator ("C?", "R?", or empty) — useless for telling two apart —
// so fall back to the primitiveId in that case.
func label(c layoutComp) string {
	d := c.Designator
	if d != "" && !strings.HasSuffix(d, "?") {
		return d
	}
	if c.ID != "" {
		if d != "" {
			return d + "@" + c.ID
		}
		return c.ID
	}
	return d
}

func bboxCenter(b layoutBBox) (x, y float64) { return (b.MinX + b.MaxX) / 2, (b.MinY + b.MaxY) / 2 }

// simDesLess orders designators naturally (C2 < C10) and totally.
func simDesLess(a, b string) bool {
	ma, mb := simDesRe.FindStringSubmatch(a), simDesRe.FindStringSubmatch(b)
	if ma != nil && mb != nil {
		if ma[1] != mb[1] {
			return ma[1] < mb[1]
		}
		na, _ := strconv.Atoi(ma[2])
		nb, _ := strconv.Atoi(mb[2])
		if na != nb {
			return na < nb
		}
		if ma[3] != mb[3] {
			return ma[3] < mb[3]
		}
	}
	return a < b
}

// schLayoutPartType is the componentType of a real placed device. Only these
// participate in placement geometry by default. The drawing sheet / title block
// (componentType "sheet") spans the whole page, so including it false-flags an
// overlap against nearly every component; the various flag/label/port primitives
// (netflag/netport/netlabel/…) are likewise not physical parts. See issue #13.
const schLayoutPartType = "part"

// endpointFor returns the stub's far end. Only the coordinate ALONG the stub is
// snapped; the perpendicular one stays exactly on the pin, keeping the stub
// orthogonal (a diagonal stub fails to create).
func endpointFor(pinX, pinY, offset float64, dir string) (x, y float64) {
	switch dir {
	case "up":
		return pinX, acSnapGrid(pinY + offset)
	case "down":
		return pinX, acSnapGrid(pinY - offset)
	case "left":
		return acSnapGrid(pinX - offset), pinY
	case "right":
		return acSnapGrid(pinX + offset), pinY
	}
	return pinX, pinY
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// zoneNoteSize 是一个区「已登记说明里最大的一条」的渲染尺寸。
type zoneNoteSize struct{ W, H float64 }

// parseLayoutComps extracts the minimal layoutComp slice from a components.list
// result map (components: [{primitiveId, designator, bbox:{minX..}}...]).
func parseLayoutComps(result map[string]any) ([]layoutComp, error) {
	raw, ok := result["components"].([]any)
	if !ok {
		return nil, fmt.Errorf("unexpected components.list result: missing components array")
	}
	if countRaw, present := result["count"]; present {
		count, countOK := finiteFloat(countRaw)
		if !countOK || count != math.Trunc(count) || int(count) != len(raw) {
			return nil, fmt.Errorf("unexpected components.list result: count=%v does not prove the %d returned component record(s)", countRaw, len(raw))
		}
	}
	out := make([]layoutComp, 0, len(raw))
	for i, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unexpected components.list result: components[%d] is not an object", i)
		}
		c := layoutComp{
			ID:            asString(m["primitiveId"]),
			Designator:    asString(m["designator"]),
			ComponentType: asString(m["componentType"]),
			Net:           asString(m["net"]),
		}
		x, xOK := finiteFloat(m["x"])
		y, yOK := finiteFloat(m["y"])
		if xOK && yOK {
			c.X, c.Y, c.AnchorAvailable = x, y, true
		} else {
			c.GeometryErrors = append(c.GeometryErrors, "anchor x/y missing, non-numeric, or non-finite")
		}
		if rot, rotOK := finiteFloat(m["rotation"]); rotOK {
			c.Rotation = &rot
		}
		if c.ID == "" {
			c.GeometryErrors = append(c.GeometryErrors, "primitiveId is empty")
		}

		if bboxRaw, present := m["bbox"]; present {
			bm, bboxObject := bboxRaw.(map[string]any)
			if !bboxObject {
				c.GeometryErrors = append(c.GeometryErrors, "bbox is not an object")
			} else {
				minX, okMinX := finiteFloat(bm["minX"])
				minY, okMinY := finiteFloat(bm["minY"])
				maxX, okMaxX := finiteFloat(bm["maxX"])
				maxY, okMaxY := finiteFloat(bm["maxY"])
				if !okMinX || !okMinY || !okMaxX || !okMaxY ||
					maxX <= minX || maxY <= minY {
					c.GeometryErrors = append(c.GeometryErrors, "bbox edges are missing, non-finite, or non-positive")
				} else {
					c.BBox = &layoutBBox{MinX: minX, MinY: minY, MaxX: maxX, MaxY: maxY}
				}
			}
		}

		pinsRaw, pinsPresent := m["pins"]
		pins, pinsArray := pinsRaw.([]any)
		explicitAvailable, proofPresent := m["pinsAvailable"].(bool)
		c.PinsProofKnown = proofPresent

		if v, ok := m["netlistAvailable"].(bool); ok {
			c.NetlistAvailable = &v
		}
		if pinErr := strings.TrimSpace(asString(m["pinsError"])); pinErr != "" {
			c.GeometryErrors = append(c.GeometryErrors, "pin read failed: "+pinErr)
			explicitAvailable = false
			proofPresent = true
			c.PinsProofKnown = true
		}
		switch {
		case proofPresent && !explicitAvailable:
			c.PinsAvailable = false
			if pinsPresent && pinsArray {
				c.GeometryErrors = append(c.GeometryErrors, "pinsAvailable=false conflicts with a pins array")
			}
		case proofPresent && explicitAvailable && !pinsArray:
			c.GeometryErrors = append(c.GeometryErrors, "pinsAvailable=true but pins is not an array")
		case proofPresent && explicitAvailable:
			c.PinsAvailable = true
		case !proofPresent && pinsArray:

			c.PinsAvailable = true
		}
		if c.PinsAvailable {
			pinsValid := true
			for pi, pp := range pins {
				pm, ok := pp.(map[string]any)
				if !ok {
					c.GeometryErrors = append(c.GeometryErrors, fmt.Sprintf("pins[%d] is not an object", pi))
					pinsValid = false
					continue
				}
				px, pxOK := finiteFloat(pm["x"])
				py, pyOK := finiteFloat(pm["y"])
				if !pxOK || !pyOK {
					c.GeometryErrors = append(c.GeometryErrors, fmt.Sprintf("pins[%d] x/y missing, non-numeric, or non-finite", pi))
					pinsValid = false
					continue
				}
				c.Pins = append(c.Pins, layoutPin{
					Number: asString(pm["pinNumber"]),
					X:      px,
					Y:      py,
				})
			}
			if !pinsValid {
				c.PinsAvailable = false
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// parseSchWirePolylines turns raw wire records into schGroupWire. Records
// without an id, with fewer than four coordinates or with any non-finite or
// nested coordinate are skipped, as the original escape-hatch read did.
func parseSchWirePolylines(raw []any, idKey string) []schGroupWire {
	out := make([]schGroupWire, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := asString(m[idKey])
		lineRaw, _ := m["line"].([]any)
		if id == "" || len(lineRaw) < 4 {
			continue
		}
		pts := make([]float64, 0, len(lineRaw))
		valid := true
		for _, v := range lineRaw {
			f, ok := finiteFloat(v)
			if !ok {
				valid = false
				break
			}
			pts = append(pts, f)
		}
		if valid {
			wire := schGroupWire{ID: id, Points: pts, Net: strings.TrimSpace(asString(m["net"]))}

			if len(pts)%4 == 0 {
				wire.ObservedSegments = make([][4]float64, 0, len(pts)/4)
				for i := 0; i+3 < len(pts); i += 4 {
					wire.ObservedSegments = append(wire.ObservedSegments, [4]float64{pts[i], pts[i+1], pts[i+2], pts[i+3]})
				}
			}
			out = append(out, wire)
		}
	}
	return out
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// fetchSchWirePolylines pulls every wire's {primitiveId, polyline} via the
// debug.exec_js hatch: the typed components.list `wires` payload flattens to
// segments WITHOUT primitiveIds, and group-move must name the wire primitives
// it moves. Read-only; same hatch precedent as autolayout-official/zone-draw.
// Wire read sources: the typed schematic.wire.list action, or the
// debug.exec_js read kept for connectors that predate it.
const (
	schWireReadTyped     = "typed"
	schWireReadDebugExec = "debug-exec"
	// schWireReadScene: the wires came from a scene file, not from the editor.
	schWireReadScene = "scene"
)

// tidyRestoreKind 从原标记推回 connect_pin 的 kind。netport 的 in/out/bi 子型
// components.list 不区分,回滚统一 net_port_bi(best-effort,net 名保真)。
func tidyRestoreKind(markerType, net string) string {
	switch markerType {
	case "netflag":
		if tidyNetClass(net) == "ground" {
			return "ground"
		}
		return "power"
	case "netport":
		return "net_port_bi"
	}
	return ""
}

// bslPartGap 是件与件之间的最小视觉间隙。
const bslPartGap = bapObstacleGap

// endpointFor computes where connect_pin will land the stub end for a given
// direction/offset. MUST match the connector's switch (extension/src/actions.ts,
// schematicPowerConnectPin): y-UP coords — 'up' increases y, 'down' decreases
// y — so the planned geometry equals the geometry connect_pin actually creates.
// acSchGrid mirrors the connector's SCH_GRID: EasyEDA Pro snaps a created
// netflag/netport's connection pin to a 5-unit grid, and connect_pin aligns the
// stub endpoint to the same grid so the two coincide. The planner MUST snap too —
// scoring an un-snapped endpoint means the geometry checks run on coordinates the
// board will never hold. That cost a real short: a stub planned to (545,272)
// scored "clear" of a foreign-net wire lying at y=270, then landed at (545,270)
// — ON that wire — merging USB_DP into the CC1 net. 5, not 10: many footprints
// have pins on the odd 5-grid, and a 10-snap would pull the endpoint off the pin
// axis into a diagonal stub.
const acSchGrid = 5

// tidyNetClass 把网名分为 ground / power / signal("" = 未连接)。地族在前:
// GND/AGND/PGND/DGND/VSS;电源族 = VCC/VDD/VBUS/VBAT/VIN 或电压轨命名
// (5V / +5V / -5V / 3V3 / 3.3V / 12V0 …)。
func tidyNetClass(net string) string {
	n := strings.ToUpper(strings.TrimSpace(net))
	if n == "" {
		return ""
	}
	for _, g := range []string{"GND", "AGND", "PGND", "DGND", "VSS"} {
		if n == g || strings.HasPrefix(n, g+"_") {
			return "ground"
		}
	}
	for _, p := range []string{"VCC", "VDD", "VBUS", "VBAT", "VIN"} {
		if n == p || strings.HasPrefix(n, p+"_") {
			return "power"
		}
	}
	n = strings.TrimPrefix(n, "+")
	n = strings.TrimPrefix(n, "-")
	digits, seenV := 0, false
	for _, r := range n {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == 'V':
			seenV = true
		case r == '.':
		default:
			return "signal"
		}
	}
	if digits > 0 && seenV {
		return "power"
	}
	return "signal"
}

// predictedMarkerBBox returns the conservative rendered body bbox for a marker
// placed at endpoint (x,y), keyed by its family and visual stub direction.
//
// **全部四个方向都按 y-UP 语义**:'up' 的 body 在端点上方(y 更大),'down' 在下方
// (y 更小),与 endpointFor / 连接器 schematicPowerConnectPin 同一口径。
//
// 这段注释以前写的是反的("up occupies y-Far..y-Near"),还警告不要改成语义符号
// —— 实测推翻了它:`sch connect --x 200 --y 200 --kind gnd --direction down
// --offset 40` 落到端点 (200,160),旗的真实 bbox 是 y 140.5..150.5,在端点**下方**
// (Near=9.5 / Far=19.5,与 ground profile 吻合)。原注释和当时的代码一起把竖直
// 碰撞检查指到了空位置。改这两支前请照上面那条命令实测,别照注释推理。
func predictedMarkerBBox(x, y float64, canonicalKind, direction, net string) layoutBBox {
	if canonicalKind == "net_label" {

		return layoutBBox{MinX: x, MinY: y, MaxX: x + acNetLabelTextWidth(net), MaxY: y + acNetLabelTextHeight}
	}
	body := predictedMarkerBody(x, y, canonicalKind, direction, net)
	if band := predictedFlagTextBand(x, y, body, canonicalKind, direction, net); band != nil {
		return layoutBBox{
			MinX: math.Min(body.MinX, band.MinX), MinY: math.Min(body.MinY, band.MinY),
			MaxX: math.Max(body.MaxX, band.MaxX), MaxY: math.Max(body.MaxY, band.MaxY),
		}
	}
	return body
}

// schMarkerOverlapEps 是 marker-overlap / titleblock-overlap 的重叠判定阈值
// (issue #148)。`sch check --overlap-eps` 与 `sch destagger --overlap-eps` 共用
// 同一个默认 —— 两边一旦漂移就会出现"check 报重叠、destagger 说不重叠"的
// 死循环。
//
// 0.5 → 1.0(2026-08-17):引脚节距 10 的 IC 引脚列上,netport 标签高 11,任何
// 同侧相邻两支标签**必然**恰好竖向重叠 1 单位 —— 换方向/offset/stagger 都消不掉
// (标签 70+ 宽,x 区间必相交)。真机 P3 复验时 9 条 69×1/81×1 的"重叠"全是这类
// 字体现实,而判据给的修法一条也执行不了 —— 判据必须给能执行的下一步,给不出
// 就该容忍。≥2 单位的真实叠(如 GND 旗压 MCU_TX 标签 6 单位)仍然报。
const schMarkerOverlapEps = 1.0

// makePlacement converts a target bbox-CENTER into the part's new ANCHOR
// coordinate (modify sets the anchor). Moving translates anchor and bbox by the
// same vector, so newAnchor = oldAnchor + (targetCenter - oldBBoxCenter).
// schAnchorGrid is the schematic placement grid the final part ANCHOR must land
// on. EasyEDA snaps a netflag/netport's connection pin to a 5-unit grid, and
// symbol pins sit at multiples of 5 from the part anchor — so an off-grid
// anchor puts EVERY pin off-grid, and connect_pin stubs then fail outright
// (a horizontal stub's snapped endpoint goes diagonal → "Failed to create
// pin-stub wire") or leave the flag floating. Zone-centering math naturally
// produces fractional centers (825/4 = 206.25), which is how probe round #3
// hit this: 53/64 autoconnect failures on an autolayout-placed page.
const schAnchorGrid = 5

// overlapExtent reports the intersection extent of two bboxes and whether they
// actually overlap (positive area on both axes). Touching edges do NOT count.
func overlapExtent(a, b layoutBBox) (ox, oy float64, overlap bool) {
	ox = math.Min(a.MaxX, b.MaxX) - math.Max(a.MinX, b.MinX)
	oy = math.Min(a.MaxY, b.MaxY) - math.Max(a.MinY, b.MinY)
	return ox, oy, ox > 0 && oy > 0
}

// defaultAutoconnectRules matches the spec defaults documented in issue #24.
func defaultAutoconnectRules() autoconnectRules {
	return autoconnectRules{
		AvoidTitleBlock: true,
		AvoidPinFanout:  true,
		StaggerLabels:   true,
		OffsetMin:       18,
		OffsetMax:       80,
		OffsetStep:      6,
		MinLabelGap:     12,
	}
}

// laneStepFor 是同一条 lane 上两个 marker 的最小 offset 差:marker 的**整个占地**
// (body + 渲染出来的网名)+ 一个可见间隙。小于它,后一个会压在前一个身上。
//
// netport 的 profile 里 `Far-Near` 已经是「六边形 + 名字」的实宽(relayoutPortWidth),
// 所以这里不再另加名字 —— 加了就是翻倍,标准档位会一路铺到 228。
func laneStepFor(canonicalKind, net string) float64 {
	p := markerBBoxProfile(canonicalKind, net)
	step := (p.Far - p.Near) + acLaneGap
	switch canonicalKind {
	case "net_port_in", "net_port_out", "net_port_bi", "netport":
		step = acPortTotalLen(net) + acLaneGap
	}
	return step
}

// partitionFrameSize 是同一个函数的尺寸投影(排布器只关心装多大)。
func partitionFrameSize(content layoutBBox, titleBand, noteBand float64) (w, h float64) {
	r := partitionFrameRect(content, titleBand, noteBand)
	return r.MaxX - r.MinX, r.MaxY - r.MinY
}

// boxesOverlap is true when two bboxes share positive area.
func boxesOverlap(a, b layoutBBox) bool {
	ox := math.Min(a.MaxX, b.MaxX) - math.Max(a.MinX, b.MinX)
	oy := math.Min(a.MaxY, b.MaxY) - math.Max(a.MinY, b.MinY)
	return ox > acOverlapEps && oy > acOverlapEps
}

// schZoneNoteBandHeight 是说明带高的**唯一口径**:没有登记说明就用默认带,
// 有就按已登记说明里最高的一条推导(requiredNoteBand = 渲染高 + 带内底距)。
func schZoneNoteBandHeight(defaultBand, noteH float64) float64 {
	if noteH > 0 {
		if nb := requiredNoteBand(noteH); nb > defaultBand {
			return nb
		}
	}
	return defaultBand
}

// sheetBBoxOf pulls the sheet primitive's bbox out of a components.list parse
// (componentType "sheet"). Nil when the page exposes none.
func sheetBBoxOf(comps []layoutComp) *layoutBBox {
	for _, c := range comps {
		if c.ComponentType == "sheet" && c.BBox != nil {
			return c.BBox
		}
	}
	return nil
}

// schCluster 是一个 L1 虚拟组。
//
// Box 是包络(给布局留位用),Parts 是**组成它的每一个图元的实测 box**(判重叠用):
// 一个件的 marker 是四面星形展开的,包络矩形里大半是空的 —— 拿包络判"组间重叠"会
// 把「J1 的上方 marker 和 D1 的下方本体各占一半、谁也没压谁」也报成 ERROR。
// 判据必须落在**真实图元**上,否则它会逼着布局去躲根本不存在的碰撞。
type schCluster struct {
	Designator  string     `json:"designator"`
	PrimitiveID string     `json:"primitiveId,omitempty"`
	Device      string     `json:"device,omitempty"`
	Body        layoutBBox `json:"body"`    // 器件本体
	Box         layoutBBox `json:"box"`     // 体积:本体 ∪ 归属 marker ∪ 归属桩线
	Markers     int        `json:"markers"` // 归属的 marker 数
	Wires       int        `json:"wires"`   // 归属的桩线数(跨组的不算)
	// Members 是组成它的每一个图元的实测 box —— 判组间重叠用它,不用包络。
	Members []layoutBBox `json:"-"`
	// Detail 是每个成员的可读描述(类型/网名/bbox),--members 时打印给人核对。
	Detail []string `json:"members,omitempty"`
	// Typed 是同一份归属信息的**机器口径**(kind/net/bbox)—— phase A 收敛规划器
	// (sch_zone_follow.go)从这里折出类型化端子。Detail 只给人看;机器路径解析
	// 字符串是第二把尺,禁止。
	Typed []schClusterTyped `json:"-"`
}

// tidyStubDirection 从 pin→标记锚的位移推 stub 方向(主轴)与长度(y-UP:
// dy>0 = up)。回滚重建原连接时用。
func tidyStubDirection(pinX, pinY, anchorX, anchorY float64) (string, float64) {
	dx, dy := anchorX-pinX, anchorY-pinY
	if math.Abs(dx) >= math.Abs(dy) {
		if dx >= 0 {
			return "right", math.Abs(dx)
		}
		return "left", math.Abs(dx)
	}
	if dy >= 0 {
		return "up", math.Abs(dy)
	}
	return "down", math.Abs(dy)
}

// zaaBuildExec 由计划 + 场景快照构造全部执行指令(纯函数,断言①在此落判)。
func zaaBuildExec(out *zoneArrangeOut, scene *zaScene, opts partitionOpts) ([]zaaMemberExec, map[string]bool, error) {
	partOf := map[string]layoutComp{}
	for _, c := range scene.comps {
		if c.ComponentType == "part" || c.ComponentType == "" || c.ComponentType == schLayoutPartType {
			partOf[strings.ToUpper(label(c))] = c
		}
	}
	roots := tidyWireRoots(scene.wires)
	var markers []layoutComp
	for _, c := range scene.comps {
		if isSchMarker(c.ComponentType) {
			markers = append(markers, c)
		}
	}
	attachIdx := newTidyAttachIndex(scene.wires, roots, markers)
	rectOf := map[string]layoutBBox{}
	for _, p := range out.Arrange.Placed {
		rectOf[p.Name] = p.Rect
	}
	sweepSet := map[string]bool{}

	pageNets := map[string]bool{}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			for _, t := range g.Terms {
				pageNets[t.Net] = true
			}
		}
	}
	var rebuild []string
	var execs []zaaMemberExec
	for _, z := range out.Zones {
		rect, ok := rectOf[z.Name]
		if !ok {
			return nil, nil, fmt.Errorf("区 %s 有收敛计划但无落位框(内部不一致)", z.Name)
		}

		origin := zaContentOrigin(z, opts.TitleBand)
		offX := rect.MinX + origin[0] - z.Content.MinX
		offY := rect.MinY + origin[1] - z.Content.MinY
		for _, g := range z.Groups {
			d := strings.ToUpper(g.Designator)
			live, ok := partOf[d]
			if !ok || live.BBox == nil {
				return nil, nil, fmt.Errorf("计划成员 %s 不在场景快照里(内部不一致)", g.Designator)
			}
			sweepSet[d] = true
			rebuild = append(rebuild, d)

			bcx, bcy := bboxCenter(*live.BBox)
			var snaps []zaaPinSnap
			pinSide := map[string]string{}
			for _, p := range live.Pins {
				m, hasM, onWire := attachIdx.lookup(p.X, p.Y)
				if !onWire {
					continue
				}
				s := zaaPinSnap{Desig: g.Designator, Pin: p.Number, PinX: p.X, PinY: p.Y}
				if !hasM {
					s.Wired = true
				} else {
					s.Net = m.Net
					s.Kind = tidyRestoreKind(m.ComponentType, m.Net)
					s.Dir, s.Offset = tidyStubDirection(p.X, p.Y, m.X, m.Y)
				}
				snaps = append(snaps, s)

				if math.Abs(p.X-bcx) >= math.Abs(p.Y-bcy) {
					if p.X < bcx {
						pinSide[p.Number] = "left"
					} else {
						pinSide[p.Number] = "right"
					}
				} else if p.Y < bcy {
					pinSide[p.Number] = "down"
				} else {
					pinSide[p.Number] = "up"
				}
			}
			gTerms := zaaPadTermsToPins(g.Terms, snaps, pageNets)
			if err := zaaGatePinCoverage(g.Designator, snaps, gTerms); err != nil {
				return nil, nil, err
			}
			gcy := (g.Body.MinY + g.Body.MaxY) / 2
			var samePin func(zfPlacedTerm, zaaPinSnap) bool
			if !g.Rotated {
				body, liveBody := g.Body, *live.BBox
				samePin = func(t zfPlacedTerm, p zaaPinSnap) bool {
					return math.Abs((t.PinX-body.MinX)-(p.PinX-liveBody.MinX)) <= 0.5 &&
						math.Abs((t.PinY-body.MinY)-(p.PinY-liveBody.MinY)) <= 0.5
				}
			}
			terms, err := zaaMapTermsAt(snaps, gTerms, pinSide, func(t zfPlacedTerm) bool {
				return (t.BBox.MinY+t.BBox.MaxY)/2 > gcy
			}, samePin)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", g.Designator, err)
			}

			for i := range terms {
				outward := ""
				if g.Rotated {
					outward = "down"
					if terms[i].ExpectUpper {
						outward = "up"
					}
				} else {
					for _, sn := range snaps {
						if sn.Pin == terms[i].Pin {
							outward = zfPointSideOf(*live.BBox, sn.PinX, sn.PinY)
							break
						}
					}
				}
				terms[i].Jog = zaaJog(outward, terms[i].Dir)
			}
			rot := 0.0
			if live.Rotation != nil {
				rot = *live.Rotation
			}
			me := zaaMemberExec{
				Desig: g.Designator, PrimID: live.ID,
				OrigX: live.X, OrigY: live.Y, OrigRot: rot,
				Rotate: g.Rotated, Terms: terms, Snaps: snaps,
			}
			if g.Rotated {
				me.TargetCX = (g.Body.MinX+g.Body.MaxX)/2 + offX
				me.TargetCY = gcy + offY
			} else {
				me.DX = snap5(g.Body.MinX + offX - live.BBox.MinX)
				me.DY = snap5(g.Body.MinY + offY - live.BBox.MinY)
			}

			if z.Retained {
				if g.Rotated {
					return nil, nil, fmt.Errorf("断言①红(retain 刚体不变式):%s 标着「原形保留」却带转竖标记 —— 内部不一致,拒绝执行", g.Designator)
				}
				if err := zaaGateRetainRigid(g.Designator, snaps, terms); err != nil {
					return nil, nil, err
				}
				box := zaaRetainEnvelope(*live.BBox, snaps, me.DX, me.DY)
				me.RetainBox = &box
			}
			execs = append(execs, me)
		}
	}
	if err := zaaGateSetEquality(sweepSet, rebuild); err != nil {
		return nil, nil, err
	}
	return execs, sweepSet, nil
}

// titleBlockKeepout derives the title-block keep-out for the autoconnect scorer.
// It delegates to deriveSheetGeometry (the issue #26 single source of the keep-out
// ratio) so the geometry is computed in exactly one place. When the sheet bbox is
// NOT exposed it reports a provisional fallback and applies NO geometric penalty
// (returning nil), so a guessed absolute box can't corrupt scoring — the caller
// still surfaces `titleBlockProvisional` so a human knows it was not enforced.
func titleBlockKeepout(sheet *layoutBBox) (*layoutBBox, bool) {
	if sheet == nil {
		return nil, true
	}
	g := deriveSheetGeometry(sheet, nil)
	if g.TitleBlock.BBox == nil {
		return nil, true
	}
	return g.TitleBlock.BBox, false
}

// buildSchClusters 是纯函数核心:从实测几何算出每个器件的虚拟组体积。
//
// 归属走**导线本身**,不靠距离:marker 是由一根桩线连到某只引脚上的,顺着线走就知道
// 它挂在谁身上。第一版按「最近的引脚」判,lane 错开把 marker 推到 248 远时它直接判成
// 无主 —— 而那几支恰恰是惹事的那几支,于是体积算小了、判据当场失明。
//
//   - 桩线连通块只触到**一个**器件 → 这块线和挂在上面的 marker 都归它;
//   - 触到**多个**器件 → 这是两组之间的走线,**不计入任何组的体积**;线上的 marker
//     按最近引脚归给其中一个(它物理上就贴着那只脚);
//   - 完全不沾线的 marker(平台丢了线)→ 退回最近引脚,并计入 unowned 统计如果太远。
func buildSchClusters(comps []layoutComp, wires []schGroupWire) ([]schCluster, int) {
	type pinRef struct {
		owner string
		x, y  float64
	}
	var pins []pinRef
	body := map[string]layoutBBox{}
	order := []string{}
	idOf := map[string]string{}
	devOf := map[string]string{}
	for _, c := range comps {
		if c.ComponentType != "part" || c.BBox == nil {
			continue
		}
		d := label(c)
		if _, seen := body[d]; !seen {
			order = append(order, d)
		}
		body[d] = *c.BBox
		idOf[d] = c.ID
		for _, p := range c.Pins {
			pins = append(pins, pinRef{owner: d, x: p.X, y: p.Y})
		}
	}
	box := map[string]layoutBBox{}
	markers := map[string]int{}
	wireCount := map[string]int{}
	members := map[string][]layoutBBox{}
	for d, b := range body {
		box[d] = b
		members[d] = []layoutBBox{b}
	}
	growBox := func(d string, b layoutBBox) {
		cur := box[d]
		box[d] = layoutBBox{
			MinX: math.Min(cur.MinX, b.MinX), MinY: math.Min(cur.MinY, b.MinY),
			MaxX: math.Max(cur.MaxX, b.MaxX), MaxY: math.Max(cur.MaxY, b.MaxY),
		}
	}
	addMember := func(d string, b layoutBBox) {
		members[d] = append(members[d], b)
	}
	grow := func(d string, b layoutBBox) {
		growBox(d, b)
		addMember(d, b)
	}
	detail := map[string][]string{}
	typed := map[string][]schClusterTyped{}
	note := func(d, kind, net string, b layoutBBox) {
		detail[d] = append(detail[d], fmt.Sprintf("%-8s %-8s x=[%.0f,%.0f] y=[%.0f,%.0f]", kind, net, b.MinX, b.MaxX, b.MinY, b.MaxY))
		typed[d] = append(typed[d], schClusterTyped{Kind: kind, Net: net, BBox: b})
	}
	for d, b := range body {
		note(d, "part", d, b)
	}
	quant := func(x, y float64) [2]int64 {
		return [2]int64{int64(math.Round(x)), int64(math.Round(y))}
	}
	pinAt := map[[2]int64]string{}
	for _, p := range pins {
		pinAt[quant(p.x, p.y)] = p.owner
	}

	uf := map[int]int{}
	var find func(int) int
	find = func(a int) int {
		if _, ok := uf[a]; !ok {
			uf[a] = a
		}
		for uf[a] != a {
			uf[a] = uf[uf[a]]
			a = uf[a]
		}
		return a
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			uf[ra] = rb
		}
	}
	at := map[[2]int64][]int{}
	wireBox := make([]layoutBBox, len(wires))
	wireBoxValid := make([]bool, len(wires))
	wireMembers := make([][]schClusterTyped, len(wires))
	for wi, w := range wires {
		if len(w.Points) < 4 {
			continue
		}
		find(wi)

		for _, seg := range schDesignatorWireSegments(w) {
			b, ok := schVisibleWireSegmentBBox(seg)
			if !ok {
				continue
			}
			wireMembers[wi] = append(wireMembers[wi], schClusterTyped{Kind: "wire", BBox: b, WireID: w.ID, Segment: &seg})
			rawBox := layoutBBox{
				MinX: math.Min(seg[0], seg[2]), MinY: math.Min(seg[1], seg[3]),
				MaxX: math.Max(seg[0], seg[2]), MaxY: math.Max(seg[1], seg[3]),
			}
			if !wireBoxValid[wi] {
				wireBox[wi], wireBoxValid[wi] = rawBox, true
			} else {
				wireBox[wi] = schUnionBBox(wireBox[wi], rawBox)
			}
		}
		for i := 0; i+1 < len(w.Points); i += 2 {
			k := quant(w.Points[i], w.Points[i+1])
			for _, other := range at[k] {
				union(wi, other)
			}
			at[k] = append(at[k], wi)
		}
	}

	touch := map[int]map[string]bool{}
	for wi := range wires {
		if len(wires[wi].Points) < 4 || !wireBoxValid[wi] {
			continue
		}
		r := find(wi)
		if touch[r] == nil {
			touch[r] = map[string]bool{}
		}
		for i := 0; i+1 < len(wires[wi].Points); i += 2 {
			if o := pinAt[quant(wires[wi].Points[i], wires[wi].Points[i+1])]; o != "" {
				touch[r][o] = true
			}
		}
	}

	compAt := map[[2]int64]int{}
	for k, ws := range at {
		if len(ws) > 0 {
			compAt[k] = find(ws[0])
		}
	}

	for wi := range wires {
		if len(wires[wi].Points) < 4 {
			continue
		}
		r := find(wi)
		if len(touch[r]) != 1 {
			continue
		}
		for o := range touch[r] {
			growBox(o, wireBox[wi])
			for _, member := range wireMembers[wi] {
				addMember(o, member.BBox)
				note(o, "wire", "", member.BBox)
				typed[o][len(typed[o])-1] = member
			}
			wireCount[o]++
		}
	}

	nearestPin := func(x, y float64, only map[string]bool) (string, float64) {
		best, bestD := "", math.Inf(1)
		for _, p := range pins {
			if only != nil && !only[p.owner] {
				continue
			}
			if d := math.Hypot(x-p.x, y-p.y); d < bestD {
				best, bestD = p.owner, d
			}
		}
		return best, bestD
	}
	unowned := 0
	for _, c := range comps {
		if !isSchMarker(c.ComponentType) || c.BBox == nil {
			continue
		}
		owner := ""
		if r, ok := compAt[quant(c.X, c.Y)]; ok {
			switch len(touch[r]) {
			case 1:
				for o := range touch[r] {
					owner = o
				}
			case 0:
			default:
				owner, _ = nearestPin(c.X, c.Y, touch[r])
			}
		}
		if owner == "" {
			o, d := nearestPin(c.X, c.Y, nil)
			if o == "" || d > 6*schStubLen {
				unowned++
				continue
			}
			owner = o
		}
		jb := markerJudgeBBox(c)
		grow(owner, jb)
		note(owner, c.ComponentType, c.Net, jb)
		typed[owner][len(typed[owner])-1].CollisionBoxes = markerCollisionBoxes(c)
		markers[owner]++
	}

	out := make([]schCluster, 0, len(order))
	for _, d := range order {
		out = append(out, schCluster{
			Designator: d, PrimitiveID: idOf[d], Device: devOf[d],
			Body: body[d], Box: box[d], Markers: markers[d], Wires: wireCount[d],
			Members: members[d], Detail: detail[d], Typed: typed[d],
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Box.MinX != out[j].Box.MinX {
			return out[i].Box.MinX < out[j].Box.MinX
		}
		return out[i].Designator < out[j].Designator
	})
	return out, unowned
}

// ── 外框的唯一函数(用户裁定 2026-08-20)────────────────────────────────────
//
// > zone 虚拟框**就是算法算出来的**,应该依据「虚拟组(内含器件元素 + 网络标签)
// > + title + notes」**直接计算**外框。做 title + note 的时候,没有和其他虚拟组
// > 一起进收紧布局,然后才画框。
//
//	frame = f(成员 L1 虚拟组全图元的并集, 区名带高, 说明带高)
//
// 三个消费者共用这一个函数本体,不许各算各的:
//   - `zone-plan` 第一遍(planPartitions)—— 画框 + 判据的基准框;
//   - `zone-arrange` phase A 的现状口径框(rawW/rawH)与收敛后框(FrameW/FrameH);
//   - 任何新的排布/收紧路径。
//
// 此前 phase A 自己拿 `2*pad + TitleBand + NoteBand(常量)` 拼了一份 —— 而
// zone-plan 侧的说明带是按**已登记说明的实际渲染高度**算的(真机 42/55,随行数变),
// 两套带账 = 两把尺:按常量带收紧出来的框,画完再放 note 就装不下,note 探出框外。
// 这正是 9ee3e13 自己挂的那笔账(「NoteBand 是另一套带账,不知登记说明高度」)。
//
// **带高只许由内容+字号推导(noteSizeOf),绝不读 note 的落点坐标** —— 落点依赖框、
// 框又依赖带,读落点就重新引入「放一条 note → 带变 → 框动 → note 又不在带里」的
// 自增长反馈环(9ee3e13 建立的不变式,不要回退)。
//
// 说明**宽度**这一维有意不进本函数:窄框为说明横向扩边需要知道邻框与页面障碍,
// 那是规划器第二遍(reserveZoneNoteArea)的事,而第二遍与 `sch note` 的落点侧
// 共用同一个函数本体 —— 已经是同一把尺。把宽度也塞进第一遍会让「登记前 note 侧
// 算出的框」与「登记后 planner 重算的框」再次分家(先右后左扩 vs 对称扩)。
func partitionFrameRect(content layoutBBox, titleBand, noteBand float64) layoutBBox {
	return partitionFrameRectPad(content, titleBand, noteBand, partitionContentPad)
}

// zaContentOrigin 是区内容在落位框里的起点(相对框左下角):左边距 pad,
// 下方说明带 + pad。--apply 落位与 --json 的 contentOrigin 都走这一个函数。
func zaContentOrigin(z zoneArrangeZoneOut, titleBand float64) [2]float64 {
	return [2]float64{partitionContentPad, zaaZoneNoteBand(z, titleBand) + partitionContentPad}
}

func defaultPartitionOpts() partitionOpts {

	return partitionOpts{Margin: 28, Gutter: 12, TitleBand: 30,
		NoteBand: requiredNoteBand(defaultNoteBandLines * schNoteDefaultFontSize * 1.3)}
}

// titleBlockSafety is the extra clearance (schematic units) kept between a
// partition frame and the DERIVED title-block keep-out, and the tolerance the
// validator checks against. The keep-out is a ratio ESTIMATE (known-template-ratio,
// see deriveSheetGeometry) that can undershoot the rendered table; lifting by
// gutter/2=6 alone let a frame's bottom edge visibly cross the 原理图/Schematic1
// row while validation (checked against the same bare estimate) still read
// titleBlockHits=0 — a false green (live 2026-08-11). One constant is shared by
// BOTH the lift and the check so "how far we lift" and "what we gate on" can
// never drift apart again — that drift (lift by gutter/2, validate against the
// bare keepout) was the root cause. 30 (not more): HeightFrac 0.24 already covers
// the rendered table, so this is pure margin; legitimate boards place modules as
// close as ~34 above the keep-out (real six-module fixture) and must stay clean.
const titleBlockSafety = 30.0

// designatorPrefix 取位号的前导字母段("R12"→"R","LED1"→"LED")。
func designatorPrefix(d string) string {
	for i, r := range d {
		if r >= '0' && r <= '9' {
			return d[:i]
		}
	}
	return d
}

// schZoneCapacity 是一页的容量诊断。
type schZoneCapacity struct {
	Fits bool `json:"fits"`
	// NeedW/NeedH 是**最大那个模块**的框所需的净尺寸(含 pad、区名带、说明带)。
	NeedW float64 `json:"needW"`
	NeedH float64 `json:"needH"`
	// HaveW/HaveH 是扣掉页边距与图签安全带之后真正可用的尺寸。
	HaveW    float64 `json:"haveW"`
	HaveH    float64 `json:"haveH"`
	Blocking string  `json:"blockingModule,omitempty"`
}

// schZoneLabelScope 是「模块 bbox 到底罩住了多少标签」的可信度记录。
//
// 标签入框是硬约束(用户裁定 2026-08-16),所以「口径不可信」必须是**一等公民**:
// 生成侧漏掉的旗,判定侧也看不见(它俩曾共用同一个 m.BBox),于是判据恒报 0 而
// 用户截图一眼看出标签垂在框外。降级从此显式序列化,并让 moduleOutsideZone
// 按「不可信」处理(fail-closed),不许静默。
type schZoneLabelScope struct {
	Degraded bool `json:"degraded"`
	// WiresUnavailable:导线读不到 —— L1 归属整体退回距离启发式。
	WiresUnavailable bool `json:"wiresUnavailable,omitempty"`
	// NoPinGeometry:认领的件在本次回读里没有引脚几何。**这是 2026-08-20 真机
	// 那次假绿的真凶**:`computePartitionPlan` 拉几何时只要了 includeBBox,没要
	// includePins,于是 buildSchClusters 一个 marker/桩线都归不了属,每个 L1 组的
	// 体积退化成器件本体 —— clusterOf 非空、每个键都在,degraded 却是 false。
	NoPinGeometry []string `json:"noPinGeometry,omitempty"`
	// NoCluster:认领的件在本页有 bbox,却没有对应的 L1 组记录。
	NoCluster []string `json:"noCluster,omitempty"`
	// OffPage:认领的件不在本页(跨页认领,信息项,不算降级)。
	OffPage []string `json:"offPage,omitempty"`
	// UnownedMarkers:既不沾任何导线、离谁都远的 marker 数(信息项)。
	UnownedMarkers int `json:"unownedMarkers,omitempty"`
}

// untrusted 报告某个位号的 L1 组体积是否不可信(判定侧据此 fail-closed)。
func (s schZoneLabelScope) untrusted(desig string) bool {
	if s.WiresUnavailable {
		return true
	}
	key := strings.ToUpper(desig)
	return strInSlice(s.NoPinGeometry, key) || strInSlice(s.NoCluster, key)
}

// zoneNotePins 是「说明带钉在哪条边上」的**唯一事实来源**:那条边由器件区
// (content)直接算出,随计划落盘。任何消费者(`sch note` 的落点求解、`sch check`
// 的 note-outside-zone 处方)只**读**它,绝不从框反推 —— 框会为说明横向扩边、
// 向下下探,从扩过的框反推带边就是第二把尺(2026-08-20 真机定案)。
//
// **只有一条钉边**:说明带恒在框底(设计正本第 2 条「区名左上、说明左下」)。
// 曾短暂存在过的 Top/Title(顶带钉边)已随「上翻退路」一并回滚 —— 底带走不通
// 是 blocked,不是换条带。
type zoneNotePins struct {
	// Bottom 是**带顶** = 器件区下沿(content.MinY - partitionContentPad)。
	// 框为说明下探时它固定不动 —— 器件区一寸不挤。
	Bottom float64 `json:"bottom"`
}

// partitionModule is one functional module: a name + the union bbox of its parts.
type partitionModule struct {
	Name string `json:"name"`
	// BBox 是画框口径(器件 ∪ 近旁 marker——旗要被框住,live 2026-08-12:GND 全
	// 垂出框外);CoreBBox 是校验口径(仅器件):moduleOutsideZone / titleBlockHits
	// / labelCollisions 用它——旗贴图签安全带或与区名带擦边是注释级余量问题,
	// 不该 hard-block 整个分区框。CoreBBox 零值时回退 BBox(手写测试兼容)。
	BBox     layoutBBox `json:"bbox"`
	CoreBBox layoutBBox `json:"coreBBox,omitempty"`
	// NoteHeight / NoteWidth 是该模块**已登记说明**(claim.NoteIDs)里最大的一条
	// 渲染高/宽(noteSizeOf,内容+字号 → 行数×行高 / 最长行宽)。说明带按这两个
	// 维度预留(见 planPartitions 的第二遍 reserveZoneNoteArea)。
	// **只许由内容+字号推导,绝不从 note 的落点 bbox 反推** —— 落点依赖框、框又
	// 依赖带,读落点就会重新引入「放一条 note → 带变 → 框动 → note 又不在带内」
	// 的自增长反馈环(根因 C 的翻版)。内容与字号不随框动,幂等。
	//
	// 宽度这一维是 2026-08-19 补的:此前只有高度参与预留,而 note-outside-zone
	// 判的是严格框包含 —— 435 宽的说明配 435 宽的框,生成侧说"放得下"、判定侧说
	// "在框外",两把尺。
	NoteHeight float64 `json:"noteHeight,omitempty"`
	NoteWidth  float64 `json:"noteWidth,omitempty"`
}

// validatePartitionsWithJudge 是带独立判定输入的完整校验。judge=nil 时退回旧的
// 「按生成侧 m.BBox 判」——**只有纯几何单测和 zaValidate(框级四项)能用**,
// 活体路径必须给 judge,否则判据看不见上游漏掉的标签。
func validatePartitionsWithJudge(plan partitionPlan, modules []partitionModule,
	keepout *layoutBBox, judge *partitionJudge) partitionValidation {
	var v partitionValidation
	ps := plan.Partitions

	safe := inflatedTitleKeepout(keepout)
	coreOf := map[string]layoutBBox{}
	for _, m := range modules {
		coreOf[m.Name] = moduleCoreBBox(m)
	}
	for _, p := range ps {
		if !bboxContains(plan.Sheet, p.BBox) {
			v.SheetOverflow++
		}
		if safe != nil && boxesOverlap(p.BBox, *safe) {

			hard := keepout != nil && boxesOverlap(p.BBox, *keepout)
			var coreUnion layoutBBox
			hasCore := false
			for _, name := range p.Modules {
				core, ok := coreOf[name]
				if !ok {
					continue
				}
				if !hasCore {
					coreUnion, hasCore = core, true
				} else {
					coreUnion = layoutBBox{MinX: minF(coreUnion.MinX, core.MinX), MinY: minF(coreUnion.MinY, core.MinY),
						MaxX: maxF(coreUnion.MaxX, core.MaxX), MaxY: maxF(coreUnion.MaxY, core.MaxY)}
				}
				if boxesOverlap(core, *safe) {
					hard = true
				}
			}
			if hard {
				v.TitleBlockHits++
				v.TitleBlockDetail = append(v.TitleBlockDetail, titleBlockHitDetail(p, coreUnion, hasCore, *safe))
			}
		}

		if p.BBox.MinX-plan.Sheet.MinX < sheetEdgeMinGap || plan.Sheet.MaxX-p.BBox.MaxX < sheetEdgeMinGap ||
			p.BBox.MinY-plan.Sheet.MinY < sheetEdgeMinGap || plan.Sheet.MaxY-p.BBox.MaxY < sheetEdgeMinGap {
			v.SheetMarginHits++
		}
	}
	for i := 0; i < len(ps); i++ {
		for j := i + 1; j < len(ps); j++ {
			if boxesGapOverlap(ps[i].BBox, ps[j].BBox, plan.FrameGap) {
				v.PartitionOverlap++
				v.PartitionOverlapDetail = append(v.PartitionOverlapDetail,
					partitionOverlapDetail(plan.Sheet, ps[i], ps[j], plan.FrameGap))
			}
		}
	}
	partOf := map[string]layoutBBox{}
	for _, p := range ps {
		for _, name := range p.Modules {
			partOf[name] = p.BBox
		}
	}

	for _, m := range modules {
		pb, ok := partOf[m.Name]
		if !ok {
			v.ModuleOutsideZone++
			v.ModuleOutsideDetail = append(v.ModuleOutsideDetail,
				fmt.Sprintf("%s:没有分配到任何分区框", m.Name))
			continue
		}
		if judge == nil {
			if !bboxContains(pb, m.BBox) {
				v.ModuleOutsideZone++
				v.ModuleOutsideDetail = append(v.ModuleOutsideDetail,
					fmt.Sprintf("%s:模块体积 %s 探出框 %s", m.Name, bboxText(m.BBox), bboxText(pb)))
			}
			continue
		}
		if why := judgeModuleLabels(m.Name, pb, judge); len(why) > 0 {
			v.ModuleOutsideZone++
			v.ModuleOutsideDetail = append(v.ModuleOutsideDetail, why...)
		}
	}

	for _, p := range ps {
		for _, m := range modules {
			core := moduleCoreBBox(m)
			if !strInSlice(p.Modules, m.Name) || !boxesOverlap(p.TitleBBox, core) {
				continue
			}
			v.LabelCollisions++

			ox, oy, _ := overlapExtent(p.TitleBBox, core)
			v.LabelCollisionDetail = append(v.LabelCollisionDetail, fmt.Sprintf(
				"区 [%s] 的区名标题带 %s 压住模块 %s 的本体 %s(重叠 %.0f×%.0f)—— "+
					"标题带恒在框顶,出路二选一:① 把该模块往下让至少 %.0f"+
					"(`easyeda sch group-move --group %s --dy -%.0f`,y-UP:负值向下);"+
					"② 缩小区名字号(`sch zone-draw --font-size <更小>`)让标题带变矮",
				strings.Join(p.Modules, "+"), bboxText(p.TitleBBox), m.Name, bboxText(core),
				ox, oy, oy, m.Name, oy))
		}
	}
	return v
}

// pointOnPolyline reports whether the point lies on any edge of the polyline.
func pointOnPolyline(px, py float64, pts []float64, eps float64) bool {
	if len(pts) == 2 {
		return pointsClose(px, py, pts[0], pts[1], eps)
	}
	for i := 0; i+3 < len(pts); i += 2 {
		if pointOnSegment(px, py, pts[i], pts[i+1], pts[i+2], pts[i+3], eps) {
			return true
		}
	}
	return false
}

// pointOnSegment reports whether (px,py) lies within eps of segment (x0,y0)-(x1,y1)
// — endpoints AND interior. EasyEDA connects at endpoint-on-wire junctions and
// leaves merged flags mid-span (the `sch disconnect` lesson), so interior hits count.
func pointOnSegment(px, py, x0, y0, x1, y1, eps float64) bool {
	vx, vy := x1-x0, y1-y0
	wx, wy := px-x0, py-y0
	segLen2 := vx*vx + vy*vy
	if segLen2 == 0 {
		return pointsClose(px, py, x0, y0, eps)
	}
	t := (wx*vx + wy*vy) / segLen2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := x0+t*vx, y0+t*vy
	return pointsClose(px, py, cx, cy, eps)
}

// wiresTouch reports whether two polylines connect: any vertex of one lies on
// an edge of the other (covers shared endpoints AND T-junctions — EasyEDA
// merges endpoint-on-wire contact into one electrical tree).
func wiresTouch(a, b schGroupWire, eps float64) bool {
	for i := 0; i+1 < len(a.Points); i += 2 {
		if b.hasPoint(a.Points[i], a.Points[i+1], eps) {
			return true
		}
	}
	for i := 0; i+1 < len(b.Points); i += 2 {
		if a.hasPoint(b.Points[i], b.Points[i+1], eps) {
			return true
		}
	}
	return false
}

var simDesRe = regexp.MustCompile(`^([^0-9]*)([0-9]+)(.*)$`)

func acSnapGrid(v float64) float64 { return math.Round(v/acSchGrid) * acSchGrid }

func finiteFloat(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int8:
		f = float64(n)
	case int16:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint8:
		f = float64(n)
	case uint16:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	case json.Number:
		var err error
		f, err = n.Float64()
		if err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// bapObstacleGap is the min edge-to-edge clearance the block's estimated
// footprint keeps from existing parts (mirrors autolayout's PartGap).
const bapObstacleGap = 20

func acNetLabelTextWidth(net string) float64 { return acNetLabelCharWidth * float64(len(net)) }

// candidateOffsets enumerates offsets from OffsetMin to OffsetMax stepping by
// OffsetStep (inclusive of OffsetMax), **加上「长短循环」的标准档位**。
//
// 细档(6 一跳)是给评分器躲零碎障碍用的:躲一根线、错开一个引脚。但同侧第二支
// marker 要让开的不是"一点点",是前一支的**整个占地**(body + 网名 + 间隙 =
// laneStepFor,netport 上 ~85)——而它超出了 OffsetMax(80),细档里根本没有这一档。
// 真机后果:第二支只能在细档里挑个"不够深"的(60),body 正好落进前一支的名字带,
// 同一侧连出 11 处 29×1 的重叠,而且怎么调细档都跳不出去。
//
// 所以标准档位必须常驻:浅档 = OffsetMin,之后每档一个完整 laneStepFor。这就是用户
// 要的「不要阶梯,长短循环」——一档浅一档深,两档都是标准长度,相邻脚交替用。
// 三档封顶(再深就该换方向或挪件了,extendedOffsets 仍是最后的兜底)。
// acNetLabelCharWidth / acNetLabelTextHeight are a native net label's rendered
// text cell (live: TLBL_GPIO6, ten characters, measured 42 wide, one text row).
const (
	acNetLabelCharWidth  = 4.5
	acNetLabelTextHeight = 9.0
)

// predictedMarkerBody is the symbol body alone (no text band).
func predictedMarkerBody(x, y float64, canonicalKind, direction, net string) layoutBBox {
	p := markerBBoxProfile(canonicalKind, net)
	switch direction {
	case "left":
		return layoutBBox{
			MinX: x - p.Far, MinY: y - p.Cross,
			MaxX: x - p.Near, MaxY: y + p.Cross,
		}
	case "right":
		return layoutBBox{
			MinX: x + p.Near, MinY: y - p.Cross,
			MaxX: x + p.Far, MaxY: y + p.Cross,
		}

	case "up":
		return layoutBBox{
			MinX: x - p.Cross, MinY: y + p.Near,
			MaxX: x + p.Cross, MaxY: y + p.Far,
		}
	case "down":
		return layoutBBox{
			MinX: x - p.Cross, MinY: y - p.Far,
			MaxX: x + p.Cross, MaxY: y - p.Near,
		}
	default:

		return layoutBBox{
			MinX: x - p.Far, MinY: y - p.Far,
			MaxX: x + p.Far, MaxY: y + p.Far,
		}
	}
}

// predictedFlagTextBand mirrors flagTextBand (cmd_sch_marker_geom.go) — the net
// name rendered next to a power/ground flag. **判定与生成必须同一把尺**:
// `sch check` 的 marker-overlap 判的是「符号本体 ∪ 文字带」,评分器过去只预测
// 符号本体,于是它挑出的"干净"位置在 check 眼里照样重叠 —— 剩余那批
// 1.00×12.00 / 22.50×12.50 的重叠量,12 就是文字带高度本身。
// netport 的名字画在**六边形之外**,所以它和电源/地旗一样要有一条文字带:
// 本体(markerBBoxProfile)只到平台实测的 31,名字接在本体的背离锚点那一端。
// 与 check 侧的 flagTextBand 严格对称 —— 判定与生成同一把尺。
func predictedFlagTextBand(x, y float64, body layoutBBox, canonicalKind, direction, net string) *layoutBBox {
	if net == "" {
		return nil
	}
	switch canonicalKind {
	case "net_port_in", "net_port_out", "net_port_bi", "netport":
		l := acPortTotalLen(net) - acPortBodyLen
		const h = 11.0
		switch direction {
		case "left":
			return &layoutBBox{MinX: body.MinX - l, MinY: body.MinY, MaxX: body.MinX, MaxY: body.MinY + h}
		case "right":
			return &layoutBBox{MinX: body.MaxX, MinY: body.MinY, MaxX: body.MaxX + l, MaxY: body.MinY + h}
		case "up":
			return &layoutBBox{MinX: body.MinX, MinY: body.MaxY, MaxX: body.MinX + h, MaxY: body.MaxY + l}
		case "down":
			return &layoutBBox{MinX: body.MinX, MinY: body.MinY - l, MaxX: body.MinX + h, MaxY: body.MinY}
		}
		return nil
	}
	switch canonicalKind {
	case "ground", "analog_ground", "protective_ground", "protect_ground", "gnd", "agnd", "pgnd",
		"power", "vcc", "vdd":
	default:
		return nil
	}
	l := 6 * float64(len(net))
	const h = 12.0
	switch direction {
	case "right":
		return &layoutBBox{MinX: x - l, MinY: y, MaxX: x, MaxY: y + h}
	case "left":
		return &layoutBBox{MinX: x, MinY: y, MaxX: x + l, MaxY: y + h}
	case "up":
		return &layoutBBox{MinX: x - l/2, MinY: body.MaxY, MaxX: x + l/2, MaxY: body.MaxY + h}
	case "down":
		return &layoutBBox{MinX: x - l/2, MinY: body.MinY - h, MaxX: x + l/2, MaxY: body.MinY}
	}
	return nil
}

// autoconnectRules are the planner knobs. Mirrors the `rules` block of the spec
// JSON. Offsets/gaps are in schematic units (the same space connect_pin's
// `offset` and the pin/bbox coordinates live in).
type autoconnectRules struct {
	AvoidTitleBlock bool    `json:"avoidTitleBlock"`
	AvoidPinFanout  bool    `json:"avoidPinFanout"`
	StaggerLabels   bool    `json:"staggerLabels"`
	OffsetMin       float64 `json:"offsetMin"`
	OffsetMax       float64 `json:"offsetMax"`
	OffsetStep      float64 `json:"offsetStep"`
	MinLabelGap     float64 `json:"minLabelGap"`
	// OffsetCap 是桩长的**硬上限**(0 = 不设限,保持既有行为)。
	//
	// 为什么需要它:OffsetMax 只封住细档(6 一跳那一串),而 candidateOffsets 还
	// **常驻**「标准档位」min+k·laneStepFor(netport 一档 ~89,三档铺到 ~285),
	// extendedOffsets 更能铺到 3×OffsetMax 甚至跟着 laneFloor 无上界。对**自由
	// 落点**的场景这是对的(躲不开就得走远);但对「刚体平移后把原样重连回去」
	// 和「按 phase A 的收敛计划落地」这两类场景,桩长是**被规划定死的量**,
	// 评分器多走一档就等于把区框撑胖一档 —— 真机实测:group-move 一次 --dx 40
	// 把 U 组框从 315×389 撑到 523×406(+208 ≈ 两个 netport 档),phase A 的
	// 区内收敛被一次「微调」撤销大半。
	//
	// 所以调用方能给出上界时就给:枚举一律不越过它(细档 / 标准档 / 扩展档三处
	// 都夹),评分器仍在剩下的档位里自由选方向和深浅。
	OffsetCap float64 `json:"offsetCap,omitempty"`
}

// markerBBoxProfile takes the net name because a **netport renders as wide as
// its label**: relayoutPortWidth = 6*len(net)+8, floor 31. The old fixed
// Far=40.5 hard-coded that floor, so every net name longer than 3 chars was
// under-predicted — "C7_N3" really spans 38, i.e. 7 units past the prediction.
// The scorer therefore computed "just clear" for positions that render
// touching, which is exactly the 1.00–11.00-unit grazing overlaps sch check
// kept reporting. ground/power are fixed-size symbols and ignore net.
func markerBBoxProfile(canonicalKind, net string) acMarkerBBoxProfile {
	switch canonicalKind {
	case "net_port_in", "net_port_out", "net_port_bi", "netport":
		return acMarkerBBoxProfile{Near: 9.5, Far: 9.5 + acPortBodyLen, Cross: 5.5}
	case "ground", "analog_ground", "protective_ground", "protect_ground", "gnd", "agnd", "pgnd":
		return acMarkerBBoxProfile{Near: 9.5, Far: 19.5, Cross: 10.5}
	default:
		return acMarkerBBoxProfile{Near: 4.5, Far: 10.5, Cross: 5.5}
	}
}

// acLaneGap 是同侧相邻 marker 之间的可见间隙。
const acLaneGap = 8.0

// acPortTotalLen 是一支 netport 的**总占地**:六边形 + 渲染出来的名字。
//
// 这是全项目唯一的 netport 长度口径,三把尺(check 的 flagTextBand、评分器的
// markerBBoxProfile、布局的 bslReach)必须都问它要。此前各用各的:
// `relayoutPortWidth = max(31, 6×字数+8)` 本是**名字宽**的近似,却被当成总宽复用 ——
// 5 个字的 C7_N4 算出来 38,减掉六边形只剩 7,于是名字有 ~30 宽是判据看不见的,
// 用户一眼就能指出两处压着的标签,而 `sch check` 报 0。
func acPortTotalLen(net string) float64 {
	return acPortBodyLen + 6*float64(len(net)) + 8
}

// Cost-table constants (issue #24). Kept as named constants so the scorer reads
// like the table and the unit tests can assert exact figures.
const (
	// costHardReject is a sentinel far above any reachable sum of penalties +
	// offset cost, so a candidate carrying it is effectively UNUSABLE — the planner
	// only falls back to it when EVERY option is a hard reject. Used for hazards
	// EasyEDA would silently turn into a wrong connection (endpoint/path on a
	// foreign-net wire, stub crossing a non-target pin). See issue #64.
	costHardReject  = 1e9
	costPartOverlap = 10000 // endpoint/label bbox overlaps a real part bbox
	// (title-block intrusion is now a HARD reject, not a soft cost — see scoreCandidate, issue #147)
	// costPinCross is a HARD reject (issue #64 rec 2): a stub crossing a non-target
	// pin gets trimmed+connected by EasyEDA, and the post-hoc wire-over-pin rule
	// exempts endpoints on pins, so the short goes unnoticed. Never a soft penalty.
	costPinCross = costHardReject
	// costWireTouch is a HARD reject (issue #64 rec 1): a candidate stub whose
	// endpoint or path touches an existing foreign-net wire merges the two nets at
	// the junction. Never a soft penalty.
	costWireTouch     = costHardReject
	costFlagCollision = 1000 // endpoint/label collides with an existing flag/port/label
	costThroughPart   = 500  // stub passes through another component bbox
	// costFoldedPort penalizes standing a long-bodied netport vertical (up/down):
	// the whole 31-long body rotates 90/270 and its net name renders SIDEWAYS —
	// the "标签折起来" readability fail users flag on dense pin columns (live
	// 2026-08-11: 10-pitch MCU columns made every horizontal candidate eat
	// costFanoutChannel, so vertical won and labels folded). 150 sits between
	// costFanoutChannel (a folded label beats squeezing past a fanout channel is
	// FALSE — horizontal-with-channel ≈ 100+ still wins) and costThroughPart /
	// costFlagCollision (a folded label DOES beat overlapping a part or another
	// label). Ground/power markers are near-square and stay exempt.
	costFoldedPort    = 150
	costFanoutChannel = 100 // too close to a preserved pin-fanout channel
	costOffsetPerUnit = 0.1 // +offset * 0.1 — prefer shorter stubs
	bonusOutwardSide  = -20 // direction matches the pin's outward side
	// costOppositeSide:首段没有沿引脚真实朝外方向离开。连接器的几何预检会拒绝
	// 这种线(垂直于 pin rotation 也不例外)，所以规划器必须使用同一判据；把它留成
	// 软惩罚会产生“dry-run 成功、真实执行被 geometry guard 拒绝”的假计划。
	costOppositeSide = costHardReject
	bonusKindDefault = -10  // direction matches the kind default (GND down / power up / port outward)
	acCoordEps       = 0.01 // coordinate-equality tolerance
	acOverlapEps     = 1e-6 // positive-length threshold for interval/area overlap
)

// requiredNoteBand 把「一条说明的渲染高度」换算成能装下它的说明带高度:
// 自动落点的带内候选把说明 bbox 底沿抬离带底 noteGap(planNoteAnchor),
// 所以带高 ≥ 说明高 + noteGap 才装得进;说明顶与器件区之间的间隙由
// partitionContentPad(24 ≥ noteGap)天然满足。**生成(planPartitions 的带高)
// 与预测(placeSchNote 的预扩)必须走同一个函数** —— 两把尺一分家,就会出现
// 「落点按 A 算、框按 B 画」的框外说明。
func requiredNoteBand(noteH float64) float64 { return noteH + noteGap }

// schClusterTyped 是一个归属成员的类型化记录。
type schClusterTyped struct {
	Kind string // part | wire | netflag | netport | netlabel …
	Net  string
	BBox layoutBBox
	// CollisionBoxes separates a marker's symbol/text occupancy while BBox
	// retains its envelope for existing terminal/planner consumers.
	CollisionBoxes []layoutBBox
	WireID         string
	Segment        *[4]float64 // exact observed segment; nil for bodies/markers/legacy members
}

// zaaMemberExec 是一件的执行指令。
type zaaMemberExec struct {
	Desig, PrimID         string
	OrigX, OrigY, OrigRot float64
	// 非转竖件:平移 Δ(snap5,件是格点公民)。
	DX, DY float64
	// 转竖件(R1):候选 OrigRot±90,实测 pin 上下序消解;落位按目标本体中心对
	// pin 中点(旋转后 bbox 未知,pin 驱动)。
	Rotate             bool
	TargetCX, TargetCY float64
	Terms              []zaaTermExec
	Snaps              []zaaPinSnap // 本件的 pin 快照(回滚重建原料)
	// RetainBox 是「↩ 原形保留」区成员**落地后应有的** L1 包络(移动前实测几何
	// 刚体平移 DX/DY,按落地那条链 zfTermGeomCanon 复算)。非 retain 区为 nil。
	// 落地复判逐组拿它跟真机量出来的 cluster.Box 比 —— 这条判据不依赖
	// markerBBoxProfile 之外的任何规划假设,是「不动的东西真的没动」的机械形式。
	RetainBox *layoutBBox
}

// zaaPinSnap 是一只 sweep 前已连接 pin 的快照:断言②的基准 + 回滚的原料。
type zaaPinSnap struct {
	Desig, Pin string
	Net        string
	Kind       string // connect_pin 口径(ground/power/net_port_bi);"" = netlabel 等不可重建
	Dir        string // 原桩方向(回滚重建用)
	// Offset 是原桩长(pin → 标记锚的实测距离)。**曾经被丢掉**(`s.Dir, _ =
	// tidyStubDirection(...)`),于是「原形保留」区里由 zaaPadTermsToPins 合成出来的
	// 端子一律按默认短桩 zfStub 重建 —— 计划说「一个单位都不动」,落地却把桩换了长度。
	// 方向与长度是同一次观测的两半,不许只取一半。
	Offset float64
	Wired  bool // 树上无标记的普通导线直连 —— apply 盖不住,预检拒绝
	// PinX/PinY 是实测 pin 坐标:retain 刚体不变式(zaaGateRetainRigid)要按它
	// 重走一遍落地那条链,算出「不动的话该长什么样」。
	PinX, PinY float64
}

// zaaPadTermsToPins 把计划端子按实际已连接 pin 的网名多重集「同网扩容」:
// 某网的实际 pin 数 > 计划端子数时,克隆该网第一个端子补齐(J2 真机:USB-C 的
// GND 焊盘组 6 只 pin 全部接地,块计划只有 5 只 —— 同网冗余接地是合法甚至更好
// 的画布状态,不该被断言①按「集合不等」拒掉;sweep 删几只就重建几只)。
// 只扩容不收缩:实际比计划**少**仍是「删了不重建」的红线,交给 gate 原样拒。
func zaaPadTermsToPins(terms []zfPlacedTerm, pre []zaaPinSnap, pageNets map[string]bool) []zfPlacedTerm {
	planCount := map[string]int{}
	firstOf := map[string]zfPlacedTerm{}
	for _, t := range terms {
		planCount[t.Net]++
		if _, ok := firstOf[t.Net]; !ok {
			firstOf[t.Net] = t
		}
	}
	preCount := map[string]int{}
	for _, p := range pre {
		preCount[p.Net]++
	}
	out := append([]zfPlacedTerm(nil), terms...)
	nets := make([]string, 0, len(preCount))
	for net := range preCount {
		nets = append(nets, net)
	}
	sort.Strings(nets)
	for _, net := range nets {
		tpl, hasTpl := firstOf[net]
		for i := planCount[net]; i < preCount[net]; i++ {
			if hasTpl {
				out = append(out, tpl)
				continue
			}

			if !pageNets[net] {
				continue
			}
			kind := "netport"
			if cls := tidyNetClass(net); cls == "ground" || cls == "power" {
				kind = "netflag"
			}

			dir, off := "right", zfStub
			for _, p := range pre {
				if p.Net == net && p.Dir != "" {
					dir = p.Dir
					if p.Offset > 0 {
						off = p.Offset
					}
					break
				}
			}
			out = append(out, zfPlacedTerm{Kind: kind, Net: net, Dir: dir, Offset: off})
		}
	}
	return out
}

// zaaGatePinCoverage 是断言①的 pin 级形式:计划端子网名多重集必须等于该件
// 现存已连接 pin 的网名多重集 —— 少一条就是「删了不重建」的静默断线。
func zaaGatePinCoverage(desig string, pre []zaaPinSnap, terms []zfPlacedTerm) error {
	var preNets, planNets []string
	for _, p := range pre {
		if p.Wired {
			return fmt.Errorf("断言①红:%s pin%s 经普通导线直连(树上无标记)—— apply 的重建指令盖不住它,拒绝(加 --decouple-wires 把直连线改用网络端口;读不到网表(无名导线无法查重命名、两个网络名的导线无法确定以哪个为准)时仍不处理)", desig, p.Pin)
		}
		if p.Kind == "" {
			return fmt.Errorf("断言①红:%s pin%s 的连接类型无法经 connect_pin 重建(netlabel 类)—— 拒绝", desig, p.Pin)
		}
		preNets = append(preNets, p.Net)
	}
	for _, t := range terms {
		planNets = append(planNets, t.Net)
	}
	sort.Strings(preNets)
	sort.Strings(planNets)
	if strings.Join(preNets, "\x00") != strings.Join(planNets, "\x00") {
		return fmt.Errorf("断言①红:%s 计划端子 %v ≠ 已连接 pin 网 %v —— 拒绝执行,画布零改动",
			desig, planNets, preNets)
	}
	return nil
}

// zaaMapTermsAt 同 zaaMapTerms,另带第 ⓪ 轮:samePin 非空时,先按「计划端子就是从
// 这只引脚折出来的」配(网名相同 + 引脚在本体上的位置相同)。计划端子逐引脚折出时
// 带着引脚坐标,这是最硬的对应;后四轮靠桩方向猜,而接在总线上的引脚,桩方向量到的
// 是远处那面旗的方位,与引脚在哪一侧无关 —— ceshi P1 真机(2026-12-03):U2 左侧的
// +3V3/GND 引脚配到了朝右的端子,桩线钻进本体,写入前被几何门拒绝。
func zaaMapTermsAt(pre []zaaPinSnap, terms []zfPlacedTerm, pinSide map[string]string,
	termUpper func(zfPlacedTerm) bool, samePin func(zfPlacedTerm, zaaPinSnap) bool) ([]zaaTermExec, error) {
	used := map[int]bool{}
	sorted := append([]zaaPinSnap(nil), pre...)
	sort.SliceStable(sorted, func(i, j int) bool { return tidyDesignatorLess(sorted[i].Pin, sorted[j].Pin) })
	out := make([]zaaTermExec, len(terms))
	picked := make([]int, len(terms))
	for ti := range picked {
		picked[ti] = -1
	}
	if samePin != nil {
		for ti, t := range terms {
			for i, p := range sorted {
				if !used[i] && p.Net == t.Net && samePin(t, p) {
					picked[ti], used[i] = i, true
					break
				}
			}
		}
	}
	for ti, t := range terms {
		pick := picked[ti]
		for pass := 0; pass < 4 && pick < 0; pass++ {
			for i, p := range sorted {
				if used[i] || p.Net != t.Net {
					continue
				}
				switch pass {
				case 0:
					if p.Dir == "" || p.Dir != t.Dir || math.Abs(p.Offset-t.Offset) > 1e-6 {
						continue
					}
				case 1:
					if p.Dir == "" || p.Dir != t.Dir {
						continue
					}
				case 2:
					if pinSide[p.Pin] != t.Dir {
						continue
					}
				}
				pick = i
				break
			}
		}
		if pick < 0 {
			return nil, fmt.Errorf("端子 %s(%s) 找不到对应 pin(断言①已过却映射失败 = 内部不一致)", t.Net, t.Dir)
		}
		used[pick] = true
		rot, err := tidyLabelRotation(zaaConnectKind(t), t.Dir)
		if err != nil {
			return nil, err
		}
		out[ti] = zaaTermExec{Pin: sorted[pick].Pin, Kind: zaaConnectKind(t), Net: t.Net,
			Dir: t.Dir, LabelRot: rot, Offset: t.Offset, ExpectUpper: termUpper(t)}
	}
	return out, nil
}

// zaaJog 返回端子需要的拐点方向:引脚朝外方向 outward 与端子引出方向 dir 垂直时
// 是 outward,否则为空。
func zaaJog(outward, dir string) string {
	vertical := func(d string) bool { return d == "up" || d == "down" }
	if outward == "" || dir == "" || vertical(outward) == vertical(dir) {
		return ""
	}
	return outward
}

// zaaGateRetainRigid 逐 pin 比对「原形保留」区的执行指令与移动前快照。
// 纯函数;返回非 nil = 计划没兑现原形,fail-closed(画布零改动)。
func zaaGateRetainRigid(desig string, snaps []zaaPinSnap, terms []zaaTermExec) error {
	byPin := map[string]zaaPinSnap{}
	for _, s := range snaps {
		byPin[s.Pin] = s
	}
	var bad []zaaRetainDeviation
	seen := map[string]bool{}
	for _, t := range terms {
		s, ok := byPin[t.Pin]
		if !ok {
			bad = append(bad, zaaRetainDeviation{Pin: t.Pin, Note: "计划端子落到了移动前没有连接的 pin 上"})
			continue
		}
		if seen[t.Pin] {
			bad = append(bad, zaaRetainDeviation{Pin: t.Pin, Note: "同一只 pin 被两条计划端子占用(同网扩容把原形改胖了)"})
			continue
		}
		seen[t.Pin] = true
		if s.Dir != t.Dir || math.Abs(s.Offset-t.Offset) > zaaRetainEps || s.Kind != t.Kind {
			bad = append(bad, zaaRetainDeviation{Pin: t.Pin,
				WantDir: s.Dir, GotDir: t.Dir, WantOff: s.Offset, GotOff: t.Offset,
				WantKind: s.Kind, GotKind: t.Kind})
		}
	}
	for _, s := range snaps {
		if !seen[s.Pin] {
			bad = append(bad, zaaRetainDeviation{Pin: s.Pin, Note: "移动前有连接,计划却没有对应端子(原形会缺一支)"})
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Slice(bad, func(i, j int) bool { return tidyDesignatorLess(bad[i].Pin, bad[j].Pin) })
	msgs := make([]string, 0, len(bad))
	for _, d := range bad {
		msgs = append(msgs, d.String())
	}
	return fmt.Errorf("断言①红(retain 刚体不变式):%s 标着「原形保留」,但 %d 处执行指令与移动前几何不符 —— %s;拒绝执行,画布零改动。这是计划/映射缺陷不是画布问题:`sch zone-arrange --json` 看该区 retainWhy,单区搬运可先用 `sch group-move`(它走同一个内核的 preserve 策略)",
		desig, len(bad), strings.Join(msgs, ";"))
}

// zaaRetainEnvelope 按落地那条链(zfTermGeomCanon)算一件在给定平移下的落地包络:
// 本体 ∪ 每支桩线 ∪ 每支 marker。**判定与落地同一把尺** —— 复判要拿它跟真机量出来
// 的 L1 体积比,自造第二把尺就什么也证明不了。
func zaaRetainEnvelope(body layoutBBox, snaps []zaaPinSnap, dx, dy float64) layoutBBox {
	out := layoutBBox{MinX: body.MinX + dx, MinY: body.MinY + dy, MaxX: body.MaxX + dx, MaxY: body.MaxY + dy}
	has := true
	for _, s := range snaps {
		if s.Kind == "" || s.Dir == "" {
			continue
		}
		wire, marker := zfTermGeomCanon(s.PinX+dx, s.PinY+dy, s.Offset, s.Dir, s.Kind, s.Net, 0)
		zfGrow(&out, &has, wire)
		zfGrow(&out, &has, marker)
	}
	return out
}

// zaaGateSetEquality 是断言①的名单形式:sweep 集与重建集必须相等。
// J_USB 事故的直接守卫 —— 当时 sweep 按整组删(3 件),重建只轮到 1 件。
func zaaGateSetEquality(sweepSet map[string]bool, rebuild []string) error {
	seen := map[string]bool{}
	for _, d := range rebuild {
		seen[strings.ToUpper(d)] = true
	}
	var missing, extra []string
	for d := range sweepSet {
		if !seen[d] {
			missing = append(missing, d)
		}
	}
	for d := range seen {
		if !sweepSet[d] {
			extra = append(extra, d)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		return fmt.Errorf("断言①红:删除集 ≠ 重建集(sweep 有而重建没有:%v;重建有而 sweep 没有:%v)—— 拒绝执行,画布零改动",
			missing, extra)
	}
	return nil
}

// deriveSheetGeometry is the pure core: given the live sheet bbox (or nil) and
// the title block's visibility (or nil when unknown), produce the normalized
// geometry with provenance + warnings. Kept free of I/O for unit-testing.
//
// Coordinate note: EasyEDA's 图框/明细表 sits in the BOTTOM-RIGHT corner of the
// y-UP bbox space, so the carved rect is the high-x, LOW-y corner of the sheet.
func deriveSheetGeometry(sheet *layoutBBox, showTitleBlock *bool) sheetGeometry {
	g := sheetGeometry{Keepouts: []keepout{}, Warnings: []string{}}
	g.TitleBlock.Visible = showTitleBlock
	g.TitleBlock.Source = sheetSourceNone

	if sheet == nil {
		g.Warnings = append(g.Warnings,
			"no sheet primitive found (componentType \"sheet\" with bbox); cannot derive sheet bounds or title-block keep-out")
		return g
	}
	g.Sheet.BBox = sheet

	w := sheet.MaxX - sheet.MinX
	h := sheet.MaxY - sheet.MinY
	if w <= 0 || h <= 0 {
		g.Warnings = append(g.Warnings,
			"sheet bbox has non-positive dimensions; title-block keep-out not derived")
		return g
	}

	fixedSize := false

	tmpl, matched := matchSheetTemplate(w, h)
	g.Sheet.Template = tmpl.Name
	if matched {
		g.TitleBlock.Source = sheetSourceKnownTemplate
	} else {
		g.TitleBlock.Source = sheetSourceFallback
		fixedSize = true
		g.Warnings = append(g.Warnings, fmt.Sprintf(
			"sheet aspect %.3f did not match a known template; title-block keep-out is an ESTIMATE — the fixed-size A4-calibrated table anchored bottom-right, not template geometry",
			w/h))
	}

	if matched && tmpl.Name == "a-series-landscape" && !isA4LandscapeSize(w, h) {
		g.TitleBlock.Source = sheetSourceFallback
		fixedSize = true
		g.Warnings = append(g.Warnings, fmt.Sprintf(
			"title-block keep-out is calibrated for A4 landscape only; this sheet (%.0f×%.0f) is a different A-series size, so the keep-out is an ESTIMATE (the fixed-size A4 table anchored bottom-right) — verify manually before trusting it as a hard gate",
			w, h))
	}

	if showTitleBlock != nil && !*showTitleBlock {
		g.TitleBlock.Source = sheetSourceNone
		g.Warnings = append(g.Warnings,
			"title block is hidden (showTitleBlock=false); no title-block keep-out emitted")
		return g
	}
	if showTitleBlock == nil {
		g.Warnings = append(g.Warnings,
			"title-block visibility unknown (showTitleBlock not reported); assuming visible")
	}

	tbW, tbH := tmpl.TitleBlock.WidthFrac*w, tmpl.TitleBlock.HeightFrac*h
	if fixedSize {

		tbW, tbH = math.Min(titleBlockFixedW, w), math.Min(titleBlockFixedH, h)
	}
	tb := &layoutBBox{
		MinX: round2(sheet.MaxX - tbW),
		MinY: sheet.MinY,
		MaxX: sheet.MaxX,
		MaxY: round2(sheet.MinY + tbH),
	}
	g.TitleBlock.BBox = tb
	g.Keepouts = append(g.Keepouts, keepout{Name: "titleBlock", BBox: tb, Hard: true})
	return g
}

// schDesignatorWireSegments preserves the observed wire encoding. Current
// EasyEDA getState_Line flat arrays are independent four-coordinate records,
// while older tests/callers supplied a continuous vertex polyline. Never join
// independent observed records with a phantom tail-to-head diagonal.
func schDesignatorWireSegments(w schGroupWire) [][4]float64 {
	if len(w.ObservedSegments) > 0 {
		return w.ObservedSegments
	}
	segments := make([][4]float64, 0, len(w.Points)/2)
	for i := 0; i+3 < len(w.Points); i += 2 {
		segments = append(segments, [4]float64{w.Points[i], w.Points[i+1], w.Points[i+2], w.Points[i+3]})
	}
	return segments
}

// schVisibleWireSegmentBBox turns one real orthogonal wire segment into a
// positive-area member box. The epsilon is only a topological stroke: it lets a
// centreline that enters another body count as an intersection without turning
// the empty corner of a multi-segment polyline into occupied area. Planner and
// live cluster validation share this visible-stroke model.
func schVisibleWireSegmentBBox(seg [4]float64) (layoutBBox, bool) {
	x0, y0, x1, y1 := seg[0], seg[1], seg[2], seg[3]
	if math.Hypot(x1-x0, y1-y0) <= acOverlapEps {
		return layoutBBox{}, false
	}
	return layoutBBox{
		MinX: math.Min(x0, x1) - schVisibleWireHalfWidth,
		MinY: math.Min(y0, y1) - schVisibleWireHalfWidth,
		MaxX: math.Max(x0, x1) + schVisibleWireHalfWidth,
		MaxY: math.Max(y0, y1) + schVisibleWireHalfWidth,
	}, true
}

// schUnionBBox 是两框的包络。
func schUnionBBox(a, b layoutBBox) layoutBBox {
	return layoutBBox{
		MinX: math.Min(a.MinX, b.MinX), MinY: math.Min(a.MinY, b.MinY),
		MaxX: math.Max(a.MaxX, b.MaxX), MaxY: math.Max(a.MaxY, b.MaxY),
	}
}

// schStubLen 是 connect_pin 落 netflag/netport 时的标准桩长。原本以裸 30 散落在
// cmd_sch_zone_relayout.go 的四处调用里;求解器要用它算「marker 会伸出多远」,
// 两处必须消费同一个数,否则间距算出来对不上实际渲染。
const schStubLen = 30.0

// markerJudgeBBox 是 marker 参与碰撞判定的 bbox:符号本体 ∪ 文字带,与
// markerOverlapFindings 用的是同一套(否则"规划说不撞、check 说撞")。
func markerJudgeBBox(c layoutComp) layoutBBox {
	box := *c.BBox
	if band := flagTextBand(c); band != nil {
		box = layoutBBox{
			MinX: math.Min(box.MinX, band.MinX), MinY: math.Min(box.MinY, band.MinY),
			MaxX: math.Max(box.MaxX, band.MaxX), MaxY: math.Max(box.MaxY, band.MaxY),
		}
	}
	return box
}

// markerCollisionBoxes keeps the calibrated symbol and text band as separate
// occupied rectangles. Their rectangular envelope can contain empty corners;
// markerJudgeBBox remains the conservative envelope for placement and terminals.
func markerCollisionBoxes(c layoutComp) []layoutBBox {
	if c.BBox == nil {
		return nil
	}
	boxes := []layoutBBox{*c.BBox}
	if band := flagTextBand(c); band != nil {
		boxes = append(boxes, *band)
	}
	return boxes
}

// partitionFrameRectPad 是同一个外框函数的**边距参数化**形式 —— 唯一的算式仍然
// 只有一处,pad 只是它的一个参数。
//
// 为什么需要它:框由三块东西撑起来 —— **内容**(成员 L1 体积)、**版式带**(区名带
// 在顶、说明带在底,正本第 2 条的读图契约)、**边距**(partitionContentPad,纯余量)。
// 三块的可让性完全不同,而规划器早就在按这个次序让步了:撞图签让、撞纸边让、
// 「内容一寸不让」。边距是三块里唯一可以让的 —— 收紧的下界由 partitionFrameFloor
// 给出(它逐边说明了哪三条边让、哪一条不让,不是简单的 pad=0)。
func partitionFrameRectPad(content layoutBBox, titleBand, noteBand, pad float64) layoutBBox {
	return layoutBBox{
		MinX: content.MinX - pad,
		MinY: content.MinY - pad - noteBand,
		MaxX: content.MaxX + pad,
		MaxY: content.MaxY + pad + titleBand,
	}
}

// partitionContentPad is how far a partition frame extends beyond its modules'
// union bbox. Frames used to span the FULL column/row band, so a single-module
// column drew a near-page-height frame around a 230-unit cluster (visual bloat,
// live 2026-08-11); now the frame hugs content + this pad, clamped to its band.
const partitionContentPad = 24.0

// zaaZoneNoteBand 从规划输出反推这一区的说明带高 —— 框是唯一函数
// (partitionFrameRect),带高就是它的可逆量:frameH − 内容高 − 2·pad − 区名带。
// 这样复判用的带高与规划**逐区一致**,不必再读一遍 note(读第二遍就是第二把尺)。
func zaaZoneNoteBand(z zoneArrangeZoneOut, titleBand float64) float64 {
	band := z.FrameH - (z.Content.MaxY - z.Content.MinY) - 2*partitionContentPad - titleBand
	if band < 0 {
		return 0
	}
	return band
}

// defaultNoteBandLines 是区还没登记说明时,说明带按几行文字预留。SKILL 要求
// 「每模块 1~3 行」,取 2 行 —— 旧常数 26 恰好只是 2 行裸文字高(2×10×1.3),
// 没算带内底距 noteGap,带内候选点(bbox 抬高 noteGap)必然顶进器件区,于是
// 2~3 行说明结构上塞不进带、被回退链踢到框外(REPORT-esp32mini-round2 新 1)。
const defaultNoteBandLines = 2

// Legacy annotation geometry is retained for existing text and zone layouts.
// New module titles use the frame conversion pipeline; no standalone note command.
const schNoteDefaultFontSize = 10.0

func strInSlice(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// partitionJudge 是 moduleOutsideZone 的**独立判定输入**。
//
// 为什么必须独立:判据此前复用生成侧的 `m.BBox` —— 而那个 bbox 已经被上游削过
// (clusterOf 查不到就静默退回器件本体、无引脚几何时整组体积退化成本体),于是
// 「生成漏掉的标签,判定也看不见」,判据在验一个被削过的集合,结构上恒报 0。
// 真机取证 2026-08-20:POWER 页 8 个 L1 组里 5 个探出框外,moduleOutsideZone=0。
//
// 判定侧只与生成侧共享**一件事实**:谁属于哪个区(认领 / 虚拟组成员表)。
// 几何一律从活体的 L1 组表(`sch clusters` 口径)现取。
type partitionJudge struct {
	// PartsOf:区名 → 成员位号(已解析到本页的那些)。
	PartsOf map[string][]string
	// ClusterOf:位号 → 该件 L1 虚拟组的实测体积(器件本体 ∪ 它自己的 marker/桩线)。
	ClusterOf map[string]layoutBBox
	// Scope:口径可信度。不可信的位号按「探出框外」计(fail-closed)——
	// 标签入框是硬约束,验不了就不许报绿。
	Scope schZoneLabelScope
}

// moduleCoreBBox 返回校验口径 bbox(CoreBBox 未设置时回退 BBox)。
func moduleCoreBBox(m partitionModule) layoutBBox {
	z := layoutBBox{}
	if m.CoreBBox == z {
		return m.BBox
	}
	return m.CoreBBox
}

func bboxContains(outer, inner layoutBBox) bool {
	const eps = 0.01
	return inner.MinX >= outer.MinX-eps && inner.MinY >= outer.MinY-eps &&
		inner.MaxX <= outer.MaxX+eps && inner.MaxY <= outer.MaxY+eps
}

// titleBlockHitDetail 说清这一区**哪块东西**压进了图签禁区、压了多深、往哪挪。
// intruder 取「真正伸进去的那块」:器件本体优先(判据本来就按 CoreBBox 判 hard),
// 退而求其次是内容并集,再不行才是框。
func titleBlockHitDetail(p partitionRect, core layoutBBox, hasCore bool, safe layoutBBox) string {
	intruder, what := p.BBox, "框"
	if c := p.contentRect(); boxesOverlap(c, safe) {
		intruder, what = c, "模块体积"
	}
	if hasCore && boxesOverlap(core, safe) {
		intruder, what = core, "器件本体"
	}
	up := safe.MaxY - intruder.MinY
	left := intruder.MaxX - safe.MinX
	hint := zoneMoveHint(partitionZoneName(p), 0, zoneMoveStep(up))
	if left > 0 && left < up {
		hint = zoneMoveHint(partitionZoneName(p), -zoneMoveStep(left), 0)
	}
	return fmt.Sprintf("区 %q:%s %s 压进图签安全带 %s(上让 %.0f 或左让 %.0f 即可清空)—— %s",
		partitionZoneName(p), what, bboxText(intruder), bboxText(safe), math.Max(0, up), math.Max(0, left), hint)
}

// sheetEdgeMinGap is the minimum distance a partition frame edge must keep from
// the sheet border (the printed frame), feeding SheetMarginHits.
const sheetEdgeMinGap = 12.0

// boxesGapOverlap 报告两个 bbox 在外扩 gap 后是否相交 —— gap=0 即普通相交。
func boxesGapOverlap(a, b layoutBBox, gap float64) bool {
	return a.MinX-gap < b.MaxX && a.MaxX+gap > b.MinX &&
		a.MinY-gap < b.MaxY && a.MaxY+gap > b.MinY
}

// partitionOverlapDetail 逐对说清:谁顶谁、重叠多少、**是内容真交叠还是版式预留
// 顶住**(两种病修法不同)、以及最小挪动。
func partitionOverlapDetail(sheet layoutBBox, a, b partitionRect, gap float64) string {

	ox := math.Min(a.BBox.MaxX, b.BBox.MaxX) - math.Max(a.BBox.MinX, b.BBox.MinX) + gap
	oy := math.Min(a.BBox.MaxY, b.BBox.MaxY) - math.Max(a.BBox.MinY, b.BBox.MinY) + gap
	cause := "两区的成员体积本身就交叠 —— 不存在既包住各自内容、又互不重叠的一组框,只能挪件"
	if !boxesOverlap(a.contentRect(), b.contentRect()) {
		cause = "两区体积并不交叠,顶住的是版式预留(区名带/说明带 + 边距);可让的边距已经对半让到底,仍差这么多"
	}

	axes := []string{"x", "y"}
	needs := map[string]float64{"x": ox, "y": oy}
	if oy < ox {
		axes = []string{"y", "x"}
	}
	return fmt.Sprintf("区 %q ↔ 区 %q:框重叠或间距不足 %.0f×%.0f(须留 %.0f),%s。%s;或%s",
		partitionZoneName(a), partitionZoneName(b), ox, oy, gap, cause,
		zoneSeparationHint(sheet, a, b, axes[0], needs[axes[0]]),
		zoneSeparationHint(sheet, a, b, axes[1], needs[axes[1]]))
}

func bboxText(b layoutBBox) string {
	return fmt.Sprintf("(%.0f,%.0f)..(%.0f,%.0f)", b.MinX, b.MinY, b.MaxX, b.MaxY)
}

// judgeModuleLabels 逐个 L1 虚拟组判「有没有被这个框罩住」,返回可执行的说明。
// 不可信(引脚几何缺失 / 无 L1 组 / 导线读不到)一律按**探出**处理:验不了就不许
// 报绿 —— 那正是 2026-08-20 那次「五个组探出框外、判据全 0」的成因。
func judgeModuleLabels(name string, frame layoutBBox, judge *partitionJudge) []string {
	var out []string
	parts := judge.PartsOf[name]
	if len(parts) == 0 {
		return []string{fmt.Sprintf("%s:判定侧拿不到成员位号 —— L1 组口径不可信,不予放行", name)}
	}
	for _, d := range parts {
		key := strings.ToUpper(d)
		cb, has := judge.ClusterOf[key]
		if !has || judge.Scope.untrusted(key) {
			out = append(out, fmt.Sprintf(
				"%s/%s:读不到可信的 L1 虚拟组体积(标签范围口径降级)—— 先修数据再谈框:`easyeda sch clusters --members`",
				name, key))
			continue
		}
		if bboxContains(frame, cb) {
			continue
		}
		out = append(out, fmt.Sprintf("%s/%s:L1 组体积 %s 探出框 %s(%s)",
			name, key, bboxText(cb), bboxText(frame), overhangText(frame, cb)))
	}
	return out
}

func pointsClose(ax, ay, bx, by, eps float64) bool {
	dx, dy := ax-bx, ay-by
	return dx*dx+dy*dy <= eps*eps
}

// acPortBodyLen 是 netport 六边形本体的实测长度 —— 平台给的 bbox 恒为 31×11,
// 与网名无关(`C7_N3` 与 `USB_DTR` 一模一样),名字画在本体**外面**。
const acPortBodyLen = 31.0

// acMarkerBBoxProfile is the measured rendered-body envelope of one marker
// family relative to its connection endpoint. Near/Far are positive distances
// along the body's outward axis; Cross is the half-extent across that axis.
//
// These are deliberately NOT centered on the endpoint. Live getPrimitivesBBox
// calibration (EasyEDA Pro 3.2.148) showed that the marker body starts several
// units beyond the connection pin:
//
//	netport: parallel 9.5..40.5, cross ±5.5  (31×11 / 11×31)
//	ground:  parallel 9.5..19.5, cross ±10.5 (10×21 / 21×10)
//	power:   parallel 4.5..10.5, cross ±5.5  (6×11 / 11×6)
//
// Using the old endpoint-centered 24×11 box both under-estimated long netports
// and invented body area behind the endpoint. That made the scorer miss real
// marker/part collisions while penalizing clear fanout space on the circuit side.
type acMarkerBBoxProfile struct {
	Near  float64
	Far   float64
	Cross float64
}

// noteGap 是说明与任何已有图元之间的最小视觉间隙(原理图单位)。比 marker 的
// 重叠阈值大得多:贴着边不算重叠,但读起来仍然是"糊在一起"。
const noteGap = 16.0

// zaaTermExec 是一条已映射到具体 pin 的重连指令。
type zaaTermExec struct {
	Pin, Kind, Net, Dir string
	LabelRot            float64
	Offset              float64 // 计划桩长(多旗垂直梯次靠它错开;0 = connect_pin 默认)
	ExpectUpper         bool    // 转竖件消解用:该端子在计划里位于本体上方
	// Jog:引脚朝外方向与 Dir 垂直时的朝外方向(见 moveConnTerm.Jog);否则为空。
	Jog string
}

// tidyLabelRotation 是契约的「文字朝外」rotation 校准表(真机校准 2026-08-12,
// 铁则3:connect 显式传 --rotation,值只从这张表出,勿散写):
//
//	power  up   → 0(文字上)    power  down → 180   left → 90   right → 270
//	ground down → 0(文字下)    ground up   → 180   left → 270  right → 90
//	netport left → 180  right → 0(orientation.json frozenTable port 行)
//
// 全部 12 个值与 orientation.json frozenTable 逐项一致(单一真值源;其 _doc 记明
// 2026-06-29 竖直重校准时「Horizontal (left/right) was unaffected」——横向本就在
// 校准集内,autoconnect 在真机造的横向旗正是按这套值)。此前 power/ground 的
// left/right 在这里被拒 —— 那是把「本表手抄不全」误写成了「契约未校准」:
// zone-arrange --apply 首跑被 D1 的右向 GND 旗当场拦下(断言门 fail-closed 正常,
// 但拦错了对象)。表外组合(如 flag 的斜向)仍宁可报错也不猜。
func tidyLabelRotation(kind, direction string) (float64, error) {
	dir := strings.ToLower(strings.TrimSpace(direction))
	switch tidyKindFamily(kind) {
	case "power":
		switch dir {
		case "up":
			return 0, nil
		case "down":
			return 180, nil
		case "left":
			return 90, nil
		case "right":
			return 270, nil
		}
		return 0, fmt.Errorf("power flag direction %q 无效(up/down/left/right)", direction)
	case "ground":
		switch dir {
		case "down":
			return 0, nil
		case "up":
			return 180, nil
		case "left":
			return 270, nil
		case "right":
			return 90, nil
		}
		return 0, fmt.Errorf("ground flag direction %q 无效(up/down/left/right)", direction)
	case "netport":
		switch dir {
		case "left":
			return 180, nil
		case "right":
			return 0, nil

		case "up":
			return 90, nil
		case "down":
			return 270, nil
		}
		return 0, fmt.Errorf("netport direction %q 无效(up/down/left/right)", direction)
	}
	return 0, fmt.Errorf("未知 flag kind %q(power/ground 族或 netport 族)", kind)
}

// zaaConnectKind 把规划端子折成 connect_pin 口径。**映射本体在 zfCanonKind** ——
// 规划侧(端子几何预测)与落地侧(connect_pin 的 kind)必须是同一个函数,各自
// switch 会出现「预测的是 power 盒、落地的是 ground 旗」这种看不见的分家。
func zaaConnectKind(t zfPlacedTerm) string {
	return zfCanonKind(t.Kind, t.Net)
}

// zaaRetainDeviation 是一条 retain 违例的可读描述。
type zaaRetainDeviation struct {
	Pin               string
	WantDir, GotDir   string
	WantOff, GotOff   float64
	WantKind, GotKind string
	Note              string
}

func (d zaaRetainDeviation) String() string {
	if d.Note != "" {
		return fmt.Sprintf("pin%s %s", d.Pin, d.Note)
	}
	var parts []string
	if d.WantDir != d.GotDir {
		parts = append(parts, fmt.Sprintf("方向 %s→%s", d.WantDir, d.GotDir))
	}
	if math.Abs(d.WantOff-d.GotOff) > zaaRetainEps {
		parts = append(parts, fmt.Sprintf("桩长 %.0f→%.0f", d.WantOff, d.GotOff))
	}
	if d.WantKind != d.GotKind {
		parts = append(parts, fmt.Sprintf("类型 %s→%s", d.WantKind, d.GotKind))
	}
	return fmt.Sprintf("pin%s %s", d.Pin, strings.Join(parts, "、"))
}

// zaaRetainEps 是刚体判定的容差:计划端子与快照来自**同一份场景快照的同一次
// 观测**,理论上逐字相等,半格容差只是挡浮点噪声 —— 真正的缺陷(默认短桩 20
// 顶掉实测 40、端子被换到另一只同网 pin)都在一格以上。
const zaaRetainEps = 0.5

// sheetGeometry is the full normalized result, shaped to the issue #26 contract.
type sheetGeometry struct {
	SourceSha256     string         `json:"sourceSha256,omitempty"`
	CoordinateSystem string         `json:"coordinateSystem,omitempty"`
	Sheet            sheetInfo      `json:"sheet"`
	TitleBlock       titleBlockInfo `json:"titleBlock"`
	Keepouts         []keepout      `json:"keepouts"`
	Warnings         []string       `json:"warnings"`
}

// Provenance values for titleBlock.source / how the keep-out was derived.
const (
	sheetSourceKnownTemplate = "known-template-ratio" // sheet bbox live + aspect matched a template
	sheetSourceFallback      = "fallback-ratio"       // sheet bbox live, aspect unrecognized → generic ratio
	sheetSourceNone          = "none"                 // no sheet bbox, or title block hidden → no keep-out
)

// matchSheetTemplate picks the template whose aspect matches w/h within tolerance.
// Returns matched=false (and a generic template carrying the default ratio) when
// nothing matches, so the caller can downgrade provenance to fallback.
func matchSheetTemplate(w, h float64) (sheetTemplate, bool) {
	aspect := w / h
	for _, t := range sheetTemplates {
		if math.Abs(aspect-t.Aspect) <= t.AspectTol {
			return t, true
		}
	}
	return sheetTemplate{Name: "unknown", TitleBlock: defaultTitleBlockRatio}, false
}

// isA4LandscapeSize reports whether a landscape sheet is A4-sized — the size the
// title-block ratio was calibrated against (~1170×825 in EasyEDA schematic units,
// overlay-measured on 3.2.148). A ±20% band absorbs version/template variation
// without reaching A3 (×√2 ≈ 1654 wide) or A5 (÷√2 ≈ 827 wide), which share A4's
// aspect but carry the same fixed-size title block at a different fraction.
func isA4LandscapeSize(w, h float64) bool {
	const tol = 0.2
	return math.Abs(w-a4SheetW) <= a4SheetW*tol && math.Abs(h-a4SheetH) <= a4SheetH*tol
}

// titleBlockFixedW/H is the real title block's FIXED table size, derived from the
// A4 calibration (ratio × A4 sheet ≈ 702×198). Issue #172: on a non-A4 sheet the
// table does NOT scale with the page, so the honest estimate is this fixed size
// anchored to the bottom-right corner — scaling the A4 fraction up with an A3
// sheet over-reserved ~60% of the width and false-flagged mid-sheet parts.
var (
	titleBlockFixedW = defaultTitleBlockRatio.WidthFrac * a4SheetW
	titleBlockFixedH = defaultTitleBlockRatio.HeightFrac * a4SheetH
)

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Model a schematic centreline with a 1-raw topological stroke for positive-area
// member collision checks; the cluster's aggregate Box still uses the exact
// polyline envelope for page occupancy.
const schVisibleWireHalfWidth = 0.5

// flagTextBand 估算 netflag 的**文字带**:平台 getPrimitivesBBox 只包旗符号本体
// (实测 2026-08-12:GND 旗 bbox 10×21,"GND" 文字不在内)——两支旗符号相切、
// 文字互叠时 overlap=0,check 静默(用户肉眼抓出 U2 双 GND pin 挤成一坨)。
// 文字位置按实际渲染:水平旗文字在锚点内侧(pin 方向)桩线上方,竖直旗文字在
// 符号外端水平居中。宽按 6/字符估,高 12。
func flagTextBand(c layoutComp) *layoutBBox {
	if c.BBox == nil || !c.AnchorAvailable || c.Net == "" {
		return nil
	}

	if c.ComponentType == "netport" {

		long := math.Max(c.BBox.MaxX-c.BBox.MinX, c.BBox.MaxY-c.BBox.MinY)
		l := acPortTotalLen(c.Net) - long
		if l <= 0 {
			return nil
		}
		const h = 11.0
		b := *c.BBox
		switch {
		case b.MaxX <= c.X:
			return &layoutBBox{MinX: b.MinX - l, MinY: b.MinY, MaxX: b.MinX, MaxY: b.MinY + h}
		case b.MinX >= c.X:
			return &layoutBBox{MinX: b.MaxX, MinY: b.MinY, MaxX: b.MaxX + l, MaxY: b.MinY + h}
		case b.MaxY <= c.Y:
			return &layoutBBox{MinX: b.MinX, MinY: b.MinY - l, MaxX: b.MinX + h, MaxY: b.MinY}
		default:
			return &layoutBBox{MinX: b.MinX, MinY: b.MaxY, MaxX: b.MinX + h, MaxY: b.MaxY + l}
		}
	}
	if c.ComponentType != "netflag" || c.Rotation == nil {
		return nil
	}
	family := ""
	switch tidyNetClass(c.Net) {
	case "power":
		family = "power"
	case "ground":
		family = "ground"
	default:
		return nil
	}
	dir, ok := flagDirectionOf(family, *c.Rotation)
	if !ok {
		return nil
	}
	l := 6 * float64(len(c.Net))
	const h = 12.0
	switch dir {
	case "right":
		return &layoutBBox{MinX: c.X - l, MinY: c.Y, MaxX: c.X, MaxY: c.Y + h}
	case "left":
		return &layoutBBox{MinX: c.X, MinY: c.Y, MaxX: c.X + l, MaxY: c.Y + h}
	case "up":
		return &layoutBBox{MinX: c.X - l/2, MinY: c.BBox.MaxY, MaxX: c.X + l/2, MaxY: c.BBox.MaxY + h}
	case "down":
		return &layoutBBox{MinX: c.X - l/2, MinY: c.BBox.MinY - h, MaxX: c.X + l/2, MaxY: c.BBox.MinY}
	}
	return nil
}

// zoneMoveHint 折出命令行本身。y-UP 在这里必须写出来:正值向上是本仓踩过的坑。
func zoneMoveHint(zone string, dx, dy float64) string {
	if dx != 0 {
		return fmt.Sprintf("`easyeda sch zone move --zone %s --dx %+.0f`", zone, dx)
	}
	return fmt.Sprintf("`easyeda sch zone move --zone %s --dy %+.0f`(y-UP:正值向上)", zone, dy)
}

// partitionZoneName 是这一区在 `--zone` 命名空间里的名字(一区一框,恒为单名;
// 老数据里的多模块分区退回拼接名,并在提示里如实带出)。
func partitionZoneName(p partitionRect) string {
	if len(p.Modules) == 1 {
		return p.Modules[0]
	}
	return strings.Join(p.Modules, " / ")
}

// zoneMoveStep 把「至少要拉开多少」向上取整到吸附网格 —— 报一个吸不住的数,
// 等于开了一张抄下来跑不通的方子。
func zoneMoveStep(need float64) float64 {
	if need <= 0 {
		return acSchGrid
	}
	return math.Ceil(need/acSchGrid) * acSchGrid
}

// zoneSeparationHint 给出「把这一对沿 axis 拉开」的最小挪动:优先挪那个挪完还
// 留在纸面内的区;两个都会出纸面就如实说这页装不下(拆页才是出路)。
func zoneSeparationHint(sheet layoutBBox, a, b partitionRect, axis string, need float64) string {
	step := zoneMoveStep(need)
	ax, ay := bboxCenter(a.BBox)
	bx, by := bboxCenter(b.BBox)
	first, second := a, b
	if (axis == "x" && bx < ax) || (axis == "y" && by < ay) {
		first, second = b, a
	}
	type cand struct {
		zone   string
		dx, dy float64
		rect   layoutBBox
	}
	var cands []cand
	if axis == "x" {
		cands = []cand{
			{partitionZoneName(second), step, 0, shiftBBox(second.BBox, step, 0)},
			{partitionZoneName(first), -step, 0, shiftBBox(first.BBox, -step, 0)},
		}
	} else {
		cands = []cand{
			{partitionZoneName(second), 0, step, shiftBBox(second.BBox, 0, step)},
			{partitionZoneName(first), 0, -step, shiftBBox(first.BBox, 0, -step)},
		}
	}
	for _, c := range cands {
		if bboxContains(sheet, c.rect) {
			return fmt.Sprintf("沿 %s 拉开至少 %.0f:%s", axis, step, zoneMoveHint(c.zone, c.dx, c.dy))
		}
	}
	return fmt.Sprintf("沿 %s 需要拉开 %.0f,但两边挪都会出纸面 —— 这一页装不下,出路是拆页或区内收敛(`sch zone-arrange --apply`)",
		axis, step)
}

// overhangText 说清超出的方向与量 —— 判据必须给能执行的下一步。
func overhangText(frame, inner layoutBBox) string {
	var parts []string
	if d := frame.MinX - inner.MinX; d > 0.01 {
		parts = append(parts, fmt.Sprintf("左超 %.0f", d))
	}
	if d := inner.MaxX - frame.MaxX; d > 0.01 {
		parts = append(parts, fmt.Sprintf("右超 %.0f", d))
	}
	if d := frame.MinY - inner.MinY; d > 0.01 {
		parts = append(parts, fmt.Sprintf("下超 %.0f", d))
	}
	if d := inner.MaxY - frame.MaxY; d > 0.01 {
		parts = append(parts, fmt.Sprintf("上超 %.0f", d))
	}
	if len(parts) == 0 {
		return "边界擦线"
	}
	return strings.Join(parts, "、")
}

// tidyKindFamily 归并 kind 别名:power / ground / netport("" = 未知)。
func tidyKindFamily(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "power":
		return "power"
	case "ground", "gnd", "agnd", "pgnd", "dgnd",
		"analog_ground", "protective_ground", "protect_ground":
		return "ground"
	case "netport", "port", "net_port_in", "net_port_out", "net_port_bi":
		return "netport"
	}
	return ""
}

// sheetInfo describes the drawing sheet itself.
type sheetInfo struct {
	Template  string      `json:"template,omitempty"`
	BBox      *layoutBBox `json:"bbox"`
	InnerBBox *layoutBBox `json:"innerBBox,omitempty"`
}

// titleBlockInfo describes the derived title-block rectangle and its provenance.
type titleBlockInfo struct {
	Visible *bool       `json:"visible,omitempty"`
	BBox    *layoutBBox `json:"bbox,omitempty"`
	Source  string      `json:"source"`
	// Cells/Lines exist only for source=official-svg-vectors (an official
	// whole-page export); derived keep-outs never invent table structure.
	Cells []titleBlockCell `json:"cells,omitempty"`
	Lines []titleBlockLine `json:"lines,omitempty"`
}

// sheetTemplate maps a recognizable sheet (by aspect ratio) to its title-block
// footprint. A-series sheets all share the √2 aspect. NOTE: the real title block
// is a FIXED-SIZE table, NOT a constant fraction of the page — so the ratio below
// is calibrated for A4 and OVER-estimates on larger A3+ sheets (deriveSheetGeometry
// warns + downgrades provenance there; A4 is supported first, see isA4LandscapeSize).
type sheetTemplate struct {
	Name       string
	Aspect     float64 // sheet width / height
	AspectTol  float64 // match tolerance on aspect
	TitleBlock titleBlockRatio
}

// sheetTemplates is the known sheet → title-block ratio table. Mirrored for
// humans/skills in .agents/skills/easyeda-agent/references/sheet-templates.json;
// this Go table is the runtime authority (the CLI is the interface planners use).
var sheetTemplates = []sheetTemplate{
	{Name: "a-series-landscape", Aspect: 1.414, AspectTol: 0.06, TitleBlock: defaultTitleBlockRatio},
	{Name: "a-series-portrait", Aspect: 0.707, AspectTol: 0.04, TitleBlock: titleBlockRatio{WidthFrac: 0.31, HeightFrac: 0.10}},
}

// defaultTitleBlockRatio is the bottom-right title-block table's footprint as a
// fraction of an A-series LANDSCAPE sheet (also the generic fallback). Calibrated
// against the real 立创EDA 3.2.148 A4 title block by overlay-measuring the rendered
// table on ceshi (2026-07-22): the earlier 0.22×0.14 covered only the RIGHT date
// columns, leaving the 原理图/Schematic1/Board1/ceshi left half UNPROTECTED — so
// autoconnect markers (#147) and partition frames (#149) could land on it while
// every keep-out check read "clear". The real table spans ~60% of the width.
// HeightFrac re-calibrated 0.2 → 0.24 (2026-08-11): at 0.2 the keep-out top sat
// at y=165 on A4 (825 high) while the RENDERED table top measures ≈ y≈190 — a
// partition frame lifted to 165+6 visibly crossed the 原理图/Schematic1 row while
// zone-plan validation still read titleBlockHits=0 (false green). 0.24 → 198
// keeps the whole table covered with the deliberate over-estimate bias this
// table documents above.
var defaultTitleBlockRatio = titleBlockRatio{WidthFrac: 0.6, HeightFrac: 0.24}

// a4SheetW/H is the A4 landscape sheet size (EasyEDA schematic units, overlay-
// measured on 3.2.148) that defaultTitleBlockRatio was calibrated against.
const (
	a4SheetW = 1170.0
	a4SheetH = 825.0
)

// flagDirectionOf 由 stored rotation 反查旗的实际朝向(family 相关)。
func flagDirectionOf(family string, rot float64) (string, bool) {
	table, ok := flagBodyRotation[family]
	if !ok {
		return "", false
	}
	r := math.Mod(math.Mod(rot, 360)+360, 360)
	for dir, v := range table {
		if v == r {
			return dir, true
		}
	}
	return "", false
}

func shiftBBox(b layoutBBox, dx, dy float64) layoutBBox {
	return layoutBBox{MinX: b.MinX + dx, MinY: b.MinY + dy, MaxX: b.MaxX + dx, MaxY: b.MaxY + dy}
}

// titleBlockCell is one measured title-table cell from the official export.
// Text is what the exporter rendered inside it ("" for an empty value cell);
// LeftText is the text of the cell immediately to its left, which names a
// value cell by its row label (e.g. the cell right of 审阅).
type titleBlockCell struct {
	ID       string     `json:"id,omitempty"`
	BBox     layoutBBox `json:"bbox"`
	Text     string     `json:"text"`
	LeftText string     `json:"leftText,omitempty"`
}

// titleBlockLine is one drawn title-table stroke (centerline, raw y-UP).
type titleBlockLine struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// titleBlockRatio is a corner sub-rectangle of the sheet expressed as fractions
// of the sheet width/height.
type titleBlockRatio struct {
	WidthFrac  float64
	HeightFrac float64
}

// flagBodyRotation:netflag 正确朝向的 stored rotation 真值表(power/ground 全
// 四向)及 netport。SSOT 是 .agents/skills/easyeda-agent/references/orientation.json(2026-08-12
// 五点实测重校准);TestFlagBodyRotationMatchesOrientationJSON 断言两份不漂移。
var flagBodyRotation = map[string]map[string]float64{
	"power":  {"up": 0, "left": 90, "down": 180, "right": 270},
	"ground": {"up": 180, "left": 270, "down": 0, "right": 90},
	"port":   {"up": 90, "left": 180, "down": 270, "right": 0},
}
