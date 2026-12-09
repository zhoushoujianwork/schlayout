package layout

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// zoneArrangeZoneOut 是一个区的规划输出。
type zoneArrangeZoneOut struct {
	Name string `json:"name"`
	// Origin = "auto":--auto-group 分出来的组,尚未登记;已登记的区不带此字段。
	// Core 是自动组的核心器件位号(散件组为空)。
	Origin string `json:"origin,omitempty"`
	Core   string `json:"core,omitempty"`
	Mode   string `json:"mode"`
	// RawW/H 是现状口径框(L1 全图元并集 + pad + 带),对照收敛效果。
	RawW   float64         `json:"rawW"`
	RawH   float64         `json:"rawH"`
	FrameW float64         `json:"frameW"`
	FrameH float64         `json:"frameH"`
	Home   [2]float64      `json:"home"`
	Groups []zfPlacedGroup `json:"groups"` // 区内局部坐标(说明带上沿为 y=0 基准之上)
	// Retained:本区没有采纳收敛(「不得变差」门拦下,原形保留)。**无 omitempty**
	// —— false 被抹掉的话读的人分不清「没回退」与「这版没这个字段」。
	Retained bool `json:"retained"`
	// RetainWhy 是回退理由(同一句话也在 Mode 尾巴上)。
	RetainWhy string `json:"retainWhy,omitempty"`
	// Content 是收敛后全图元并集(区内局部)—— 执行侧把局部坐标映射到落位框的
	// 绝对坐标要靠它:abs = rect.Min + (pad, noteBand+pad) + (local − Content.Min)。
	Content layoutBBox `json:"content"`
	// ContentOrigin 是从落位框左下角到 Content.Min 的偏移 (pad, 说明带+pad)
	// —— 预览宿主据此把 groups 画进框里,与 --apply 落位同一函数(zaContentOrigin)。
	ContentOrigin [2]float64 `json:"contentOrigin"`
	// Current 是本区现在在页面上的框(成员现状并集套同一个外框函数),
	// 预览里淡显现状、画出「从哪儿挪到哪儿」用。
	Current layoutBBox `json:"current"`
}

// zoneArrangeOut 是 --json 的完整输出。
type zoneArrangeOut struct {
	Schema string `json:"schema"`
	// PageSemanticSha256 绑定规划所依据的那一份页面读数(见 sch_zone_arrange_preview.go);
	// --pins 与 --apply --plan 都必须与它一致。
	PageSemanticSha256 string `json:"pageSemanticSha256"`
	// WireRead 是导线读取通道:typed(schematic.wire.list,只读)或
	// debug-exec(旧连接器回退)。预览宿主只接受 typed。
	WireRead string `json:"wireRead,omitempty"`
	// Pins 是本次规划采用的固定区(区名 → 区框左下角)。
	Pins       map[string][2]float64 `json:"pins,omitempty"`
	Sheet      layoutBBox            `json:"sheet"`
	Keepout    *layoutBBox           `json:"keepout,omitempty"`
	Zones      []zoneArrangeZoneOut  `json:"zones"`
	Arrange    zaResult              `json:"arrange"`
	Validation *partitionValidation  `json:"validation,omitempty"`
	Verdict    string                `json:"verdict"` // pass | blocked
	// SheetAssumed:页上没有图框图元(sheet),按 A4-only 域界假定 1170×825 +
	// 标准图签角在规划。真机 2026-08-16:P3 的图框在一次连接器停摆期的 save 中
	// 丢失,而平台没有任何重建图框的 API(sheet 组件 uuid 为空,titleblock 写
	// 通道对无框页拒写)—— 唯一修复是**人工**在 EasyEDA UI 给该页重放图框。
	// 假定必须在输出里可见,不许静默。
	SheetAssumed bool `json:"sheetAssumed,omitempty"`
	// Unzoned 是本页上不属于任何已规划功能区的器件位号。--apply 的页级清扫会
	// 删掉整页导线再重连,而这些件的连线不在计划里 —— 有它们就拒绝落地
	// (2026-12-02 真机:P1 只有 1 区认领 4/17 件,落地后 +5V/GND 短路)。
	// 规划照出,预览宿主据此禁用「应用」并点名。
	Unzoned []string `json:"unzoned,omitempty"`
	// ApplyRefusal 是落地硬门(断言①:删除集=重建集、pin 级覆盖)对这份方案的
	// 预判:非空 = --apply 会在动画布之前以这句话拒绝(例如引脚经普通导线直连,
	// 重建指令盖不住)。纯算术,与 --apply 走同一个 zaaBuildExec;预览宿主据此
	// 提前禁用「应用」并说明原因,不必等人点了才知道。
	ApplyRefusal string `json:"applyRefusal,omitempty"`
	// Decoupled 是 --decouple-wires 下方案改用网络端口的直连网络(每只引脚一个
	// 同名端口)。落地后这些导线不再存在,连接关系不变。
	Decoupled []zaDecoupledNet `json:"decoupled,omitempty"`
	// Ties 是页上的短接符(两端都接着线的):落地不移动它,只在落位后把它的两端
	// 按各自的网络名接回,并核对引脚的连通分组与落地前一致。
	Ties []zaTieOut `json:"ties,omitempty"`
}

// zaUnzonedParts 列出场景里不在任何规划组中的器件位号(排序,纯函数)。
func zaUnzonedParts(zones []zoneArrangeZoneOut, comps []layoutComp) []string {
	planned := map[string]bool{}
	for _, z := range zones {
		for _, g := range z.Groups {
			planned[strings.ToUpper(g.Designator)] = true
		}
	}
	var out []string
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" {
			continue
		}
		if d := label(c); !planned[strings.ToUpper(d)] {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// zaUnzonedRefusal 是「页上有区外器件」的拒绝文案;没有则返回 nil。
func zaUnzonedRefusal(unzoned []string) error {
	if len(unzoned) == 0 {
		return nil
	}
	return fmt.Errorf("本页有 %d 个器件不属于任何功能区:%s —— 落地会清扫整页导线,这些件的连线不在计划里,拒绝执行,画布零改动。先把它们归入功能区(`sch zones set` / `sch group create`)再规划",
		len(unzoned), strings.Join(unzoned, " "))
}

// zoneArrangeRawFrame 是 phase A 的**现状口径框**尺寸(L1 全图元并集 + pad +
// 区名带 + 说明带)。与 zone-plan 第一遍的 partitionFirstPassRect 共用同一个函数
// 本体(partitionFrame*),同一份带高口径 —— 逐字段配对由 ruler 一致性测试钉住。
func zoneArrangeRawFrame(raw layoutBBox, opts partitionOpts, noteH float64) (w, h float64) {
	return partitionFrameSize(raw, opts.TitleBand, schZoneNoteBandHeight(opts.NoteBand, noteH))
}

// schSheetOrA4 返回活页图框 bbox;图框图元缺失时按 A4-only 域界假定(带标志)。
func schSheetOrA4(comps []layoutComp) (*layoutBBox, bool) {
	if s := sheetBBoxOf(comps); s != nil {
		return s, false
	}
	return &layoutBBox{MinX: 0, MinY: 0, MaxX: 1170, MaxY: 825}, true
}

// zfSideOf 判一支端子挂在器件本体的**哪一条边** —— phase A 收敛的入口判定。
//
// ── 口径:边界语义,不是「相对中心的位移分量谁大」(2026-08-20 真机定案)────────
//
// 首版判据是 `|dx| ≥ |dy|` —— marker 中心相对**本体中心**的主轴。它隐含假设
// 「本体近似方形」:只有方形本体上,「离中心的哪个分量大」才等价于「挂在哪条边」。
// 高瘦符号上这个假设系统性失效:ESP32-S3-WROOM-1 本体 71×421(41 脚全在左右两侧),
// marker 横向触达只有百来个单位,于是**贴在上下两端行引脚旁的 marker,|dy| 反而
// 大于 |dx|**,被判成 up/down —— 它们物理上就在左右两侧。判成 up/down 就进
// zfGenMultiPin 的垂直梯次(桩长逐支递增),真机 MCU_IO 那一区的框因此
// 449×737 → 244×863:宽收了 205,高涨了 126,直接越过可用高 765,phase B 当场
// 四条边全报「纸面放不下」。
//
// 边界语义问的是另一个问题:**marker 中心从本体 bbox 的哪条边探出去最多**。
//
//	outLeft = body.MinX − mcx   outRight = mcx − body.MaxX
//	outDown = body.MinY − mcy   outUp    = mcy − body.MaxY
//
// 取四者的 argmax。这个式子天然把本体的长宽比算了进去(高瘦本体的上下两条边
// 「远」,横向探出一点点就赢),而中心口径把长宽比丢了。marker 中心落在本体
// bbox 之内时四个量全为负,argmax 退化成「离哪条边最近」—— 同一个式子,不需要
// 特例分支。平局序 left < right < down < up(与首版一致:首版 `≥` 偏横向、
// dx==0 取 left)。
//
// 判定与实测口径的配对:落地/回退侧的 zfMeasureCluster 用 tidyStubDirection
// (pin → 标记锚的实测位移)定方向。两处判的是同一件事,必须给同一个答案 ——
// TestZfSideOf_AgreesWithMeasuredStubDirection 把这条钉住。
func zfSideOf(body, marker layoutBBox) string {
	mcx, mcy := bboxCenter(marker)
	return zfPointSideOf(body, mcx, mcy)
}

// zfPointSideOf 是同一条边界语义的**点版本**:一只引脚(或一个标记锚)从本体
// bbox 的哪条边探出去最多。zfSideOf 就是它在 marker 中心上的特化 —— 两处判的是
// 同一件事,必须是同一个函数本体(各写一份就是又造一把尺)。
//
// 引脚版是 phase A 端子朝向的**唯一真值来源**:引脚坐标是符号锁死的事实,而
// marker 位置只是上一轮布线的结果 —— 拿 marker 定朝向会让收敛跟着上一轮的残局
// 走(真机三轮不收敛的一半原因)。
func zfPointSideOf(body layoutBBox, px, py float64) string {
	best, bestOut := "left", body.MinX-px
	for _, c := range []struct {
		side string
		out  float64
	}{
		{"right", px - body.MaxX},
		{"down", body.MinY - py},
		{"up", py - body.MaxY},
	} {
		if c.out > bestOut {
			best, bestOut = c.side, c.out
		}
	}
	return best
}

// zfGroupFromCluster 把一个 L1 虚拟组折成 phase A 的类型化输入。
//
// ── 端子必须逐 **pin** 折,而且必须带上引脚坐标(2026-08-20 真机定案)────────────
//
// 首版逐 **marker** 折(c.Typed),只给类型/网名/挂侧,不给引脚位置。两处结构性
// 后果,真机 MCU_IO 连跑三轮都在同一处踩:
//
//	① **覆盖面**:cluster 的「专属 marker」规则不把共树 marker 算给本组
//	   (buildSchClusters ③:触到多个器件的导线连通块不属于任何一组),于是共树
//	   pin 在计划里根本没有端子 —— 而 --apply 是逐 pin 重建的(groupRebuildConnSpecs
//	   按活体网表出规格)。计划漏掉的那几只 pin 落地时走 autoconnect 自由评分,
//	   区框凭空胖一档,断言③ 只能如实报红。zfMeasureCluster 早就是逐 pin 折的
//	   (它的注释写着为什么),规划侧却没跟上。
//	② **朝向**:没有引脚坐标,zfGenPassive 只能**假定**两只脚在本体上下缘中线上,
//	   再按 R3 把 GND 派到下端。真机 C4/C6(rot 90,pin1=+3V3 在本体下方、
//	   pin2=GND 在本体上方)正好是反的 —— 计划把 GND 端子派给了物理上在**上面**
//	   的那只脚却给它 direction=down,把 +3V3 派给下面那只脚却给 direction=up,
//	   两根桩线双双钻进本体、当场合并 → **GND 整张网并进 +3V3**。页级网表一旦
//	   串,对账红 → 恢复段把全页 9 只地脚按自由评分重连 → 落地几何与计划无关,
//	   报文那句「计划未覆盖」其实是这条路径的产物。
//
// 所以:有实测几何(Measured,逐 pin 从活体折出)时一律按它折端子,引脚坐标折成
// **本体局部坐标**带进计划;挂侧改用引脚自己的边界语义(zfPointSideOf)。没有
// 实测(纯几何单测 / 老调用点)才退回逐 marker 的首版口径。
func zfGroupFromCluster(c schCluster, pinCount int, m *zfMeasured) zfGroup {
	g := zfGroup{
		Designator: c.Designator,
		BodyW:      c.Body.MaxX - c.Body.MinX,
		BodyH:      c.Body.MaxY - c.Body.MinY,
		MultiPin:   pinCount > 2,
	}
	if m != nil {
		// 逐 pin:落地会重建的端子集合 = 这一份(与 groupRebuildConnSpecs 同源)。
		for _, t := range m.Terms {
			g.Terms = append(g.Terms, zfTerm{Kind: t.Kind, Net: t.Net,
				Side:   zfPointSideOf(c.Body, t.PinX, t.PinY),
				PinX:   t.PinX - c.Body.MinX,
				PinY:   t.PinY - c.Body.MinY,
				HasPin: true})
		}
		return g
	}
	for _, tm := range c.Typed {
		var kind string
		switch tm.Kind {
		case "netport":
			kind = "netport"
		case "netflag", "netlabel":
			kind = "netflag"
		default:
			continue // part / wire 不是端子
		}
		g.Terms = append(g.Terms, zfTerm{Kind: kind, Net: tm.Net,
			W: tm.BBox.MaxX - tm.BBox.MinX, H: tm.BBox.MaxY - tm.BBox.MinY,
			Side: zfSideOf(c.Body, tm.BBox)})
	}
	return g
}

// zfMeasureCluster 折出一个组的**现状实测几何**(「不得变差」门回退原形的原料)。
//
// 端子逐 **pin** 折(不是逐 marker):断言①比的是「计划端子网名多重集 == 已连接
// pin 网名多重集」,只有从 pin 出发才保证多重集一致 —— 共树 pin 的 marker 归不到
// 本组(cluster 的「专属 marker」规则),逐 marker 折就会少端子,原形计划反而过不了
// 自己的门。方向/桩长由 tidyStubDirection 从 pin→标记锚的实测位移量出来,
// 与 move 内核的 preserve 策略同一口径。
//
// 返回 nil:本体 bbox 读不到(没有实测就没有原形可保)。
func zfMeasureCluster(c schCluster, part layoutComp, wires []schGroupWire, roots []int,
	markers []layoutComp) *zfMeasured {
	return zfMeasureClusterIndexed(c, part, newTidyAttachIndex(wires, roots, markers))
}

func zfMeasureClusterIndexed(c schCluster, part layoutComp, attachIdx *tidyAttachIndex) *zfMeasured {
	if part.BBox == nil {
		return nil
	}
	m := &zfMeasured{Body: *part.BBox, Box: c.Box}
	for _, p := range part.Pins {
		mk, hasM, onWire := attachIdx.lookup(p.X, p.Y)
		if !onWire || !hasM {
			continue // 悬空 / 普通导线直连:重建不了,交给 --apply 的断言①原样拒
		}
		kind := "netflag"
		if mk.ComponentType == "netport" {
			kind = "netport"
		}
		dir, off := tidyStubDirection(p.X, p.Y, mk.X, mk.Y)
		m.Terms = append(m.Terms, zfPlacedTerm{Kind: kind, Net: mk.Net, Dir: dir,
			PinX: p.X, PinY: p.Y, Offset: off})
	}
	// 确定性:平台给的 pin 顺序不进判据。自上而下、左右次之、同点按网名。
	sort.SliceStable(m.Terms, func(i, j int) bool {
		a, b := m.Terms[i], m.Terms[j]
		if a.PinY != b.PinY {
			return a.PinY > b.PinY
		}
		if a.PinX != b.PinX {
			return a.PinX < b.PinX
		}
		return a.Net < b.Net
	})
	return m
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// zaScene 是规划所用的那一份场景快照。--apply 必须与规划共用同一快照
// (判定坐标 = 落地坐标定律):重新取数得到的场景可能已变,拿它执行等于
// 按另一张图落位。
type zaScene struct {
	comps []layoutComp
	wires []schGroupWire
	// ties are the page's short symbols with both pins connected, read from the
	// page as it is (sch_zone_arrange_ties.go); tieErr is why they cannot be
	// kept through an apply.
	ties   []zaTie
	tieErr error
	// placed: short symbols the plan places with a group (primitive id →
	// stand-in designator); comps presents them as parts.
	placed map[string]string
}


// zaInput is everything a plan is computed from: one page as it was read (from
// the live editor, or from a scene file) and how to answer the two net questions
// decoupling asks. Planning itself touches nothing else.
type zaInput struct {
	project   string
	zones     map[string]*schZoneClaim
	comps     []layoutComp
	wires     []schGroupWire
	wireRead  string
	noteSizes map[string]zoneNoteSize
	nets      zaNetSource
}

// planZoneArrangeInput 是规划本身:输入一页的读数,输出两段规划。不读不写任何东西。
func planZoneArrangeInput(in zaInput, opts partitionOpts, pinReq *zoneArrangePins, auto zaAutoReq, decouple bool) (*zoneArrangeOut, *zaScene, error) {
	zones, comps, wires, wireRead, noteSizes, project := in.zones, in.comps, in.wires, in.wireRead, in.noteSizes, in.project
	var err error
	// 页面版本只看页面读数与**已登记**的认领;自动分组是规划的产物,不进哈希。
	hash := zoneArrangeSceneHash(zones, comps, wires, noteSizes)
	var autoMeta map[string]zaGroupMeta
	if auto.On {
		if auto.Groups != nil && auto.Groups.PageSemanticSha256 != hash {
			return nil, nil, fmt.Errorf("页面在修改分组之后被改动过(pageSemanticSha256 %s ≠ 当前 %s)—— 重新规划后再改分组",
				shortHash(auto.Groups.PageSemanticSha256), shortHash(hash))
		}
		if zones, autoMeta, err = zaAutoGroup(zones, comps, wires, auto.Groups); err != nil {
			return nil, nil, err
		}
		if len(zones) == 0 {
			return nil, nil, fmt.Errorf("%q 这一页没有器件可分组", project)
		}
	}
	// 解耦在分组之后:直连是归属的最强依据,分组看真实导线;规划看解耦后的场景。
	realComps, realWires, realZones := comps, wires, zones
	// plan 规划一遍。placeShorts:两端都接着线的短接符跟着与它相连的那个区一起摆
	// (区成员只在本次规划里加,不写回);否则它留在原位,落位后原地接回。
	plan := func(placeShorts bool) (*zoneArrangeOut, *zaScene, error) {
		comps, wires, zones := realComps, realWires, realZones
		var decoupled []zaDecoupledNet
		var placedShorts map[string]string
		if placeShorts {
			zones, placedShorts = zaPlaceShorts(zones, comps, wires)
			comps = zaShortsAsParts(comps, placedShorts)
		}
		if decouple {
			comps, wires, decoupled = zaDecoupleWiresIn(comps, wires, in.nets)
		}
		pins, err := checkZoneArrangePins(pinReq, hash, zones)
		if err != nil {
			return nil, nil, err
		}
		out, perr := planZoneArrangeScenePinned(zones, comps, wires, noteSizes, opts, pins)
		if perr != nil {
			return nil, nil, perr
		}
		if auto.On {
			out.PageSemanticSha256 = hash
			for i := range out.Zones {
				if m, ok := autoMeta[out.Zones[i].Name]; ok {
					out.Zones[i].Origin, out.Zones[i].Core = zaOriginAuto, m.Core
				}
			}
		}
		out.WireRead = wireRead
		out.Decoupled = decoupled
		scene := &zaScene{comps: comps, wires: wires}
		scene.placed = placedShorts
		scene.ties, scene.tieErr = zaShortTies(realComps, realWires, decoupled)
		for _, t := range scene.ties {
			out.Ties = append(out.Ties, zaTieOut{Nets: [2]string{t.Pins[0].Net, t.Pins[1].Net},
				At: [2]float64{(t.Pins[0].X + t.Pins[1].X) / 2, (t.Pins[0].Y + t.Pins[1].Y) / 2}, Part: placedShorts[t.ID]})
		}
		if out.Verdict == "pass" {
			if _, _, gerr := zaaBuildExec(out, scene, opts); gerr != nil {
				out.ApplyRefusal = gerr.Error()
			} else if scene.tieErr != nil {
				out.ApplyRefusal = scene.tieErr.Error()
			}
		}
		return out, scene, nil
	}
	out, scene, err := plan(true)
	if err != nil {
		return nil, nil, err
	}
	// 短接符随区摆放后整页排不下,而它留在原位时排得下:退回留在原位,并说明。
	if out.Verdict != "pass" && len(scene.placed) > 0 {
		if kept, keptScene, kerr := plan(false); kerr == nil && kept.Verdict == "pass" {
			for i := range kept.Ties {
				kept.Ties[i].Why = "随所在的组摆放后整页排不下"
			}
			return kept, keptScene, nil
		}
	}
	return out, scene, nil
}

// planZoneArrangeScene 是 zone-arrange 规划的**纯函数核心**:一份场景快照
// (器件 + 导线 + 认领表 + 说明带高)进,两段规划出。I/O 全部留在 computeZoneArrange
// 里 —— 这样「计划覆盖了哪些 pin」这类判据可以在离线 fixture 上机械验收,
// 不必开着 EasyEDA 才敢改规划器。
func planZoneArrangeScene(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	noteSizes map[string]zoneNoteSize, opts partitionOpts) (*zoneArrangeOut, error) {
	return planZoneArrangeScenePinned(zones, comps, wires, noteSizes, opts, nil)
}

// planZoneArrangeScenePinned 同上,另带人在预览里固定的区(区名 → 区框左下角)。
// 固定只作用于 phase B;phase A 的区形状与固定与否无关。
func planZoneArrangeScenePinned(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire,
	noteSizes map[string]zoneNoteSize, opts partitionOpts, pins map[string][2]float64) (*zoneArrangeOut, error) {

	sheet, sheetAssumed := schSheetOrA4(comps)
	keepout, _ := titleBlockKeepout(sheet)
	clusters, _ := buildSchClusters(comps, wires)
	byDesig := map[string]schCluster{}
	for _, c := range clusters {
		byDesig[strings.ToUpper(c.Designator)] = c
	}
	pinCount := map[string]int{}
	// partOf / roots / markers 是「不得变差」门回退原形时的实测原料
	// (zfMeasureCluster):逐 pin 折现状端子要它们。
	partOf := map[string]layoutComp{}
	var markers []layoutComp
	for _, c := range comps {
		if c.ComponentType == "part" {
			pinCount[strings.ToUpper(label(c))] = len(c.Pins)
			if zaIsShortPart(label(c)) {
				// 短接符按多脚件规划:保持原姿态、端子顺两只脚朝外(左右),不走
				// 两脚无源件的「一律转竖」。
				pinCount[strings.ToUpper(label(c))] = 3
			}
			partOf[strings.ToUpper(label(c))] = c
		}
		if isSchMarker(c.ComponentType) {
			markers = append(markers, c)
		}
	}
	roots := tidyWireRoots(wires)
	attachIdx := newTidyAttachIndex(wires, roots, markers)

	names := make([]string, 0, len(zones))
	for n := range zones {
		names = append(names, n)
	}
	sort.Strings(names)

	out := &zoneArrangeOut{Schema: zoneArrangeSchema, PageSemanticSha256: zoneArrangeSceneHash(zones, comps, wires, noteSizes),
		Sheet: *sheet, Keepout: keepout, SheetAssumed: sheetAssumed}
	if len(pins) > 0 {
		out.Pins = pins
	}
	var zaZones []zaZone
	// replan 记下每个区换形重排所需的输入(见下方「整页适配」)。
	type zaReplan struct {
		groups []zfGroup
		zopts  partitionOpts
	}
	var replan []zaReplan
	dom := zfDomainFor(*sheet, keepout, opts)
	for _, name := range names {
		zc := zones[name]
		if zc == nil {
			continue
		}
		var groups []zfGroup
		var raw layoutBBox
		hasRaw := false
		for _, d := range zc.Parts {
			c, ok := byDesig[strings.ToUpper(d)]
			if !ok {
				continue
			}
			// 实测先算:它既是「不得变差」门的回退原料,**也是计划端子的来源**
			// (逐 pin + 引脚坐标)—— 顺序反了就等于又回到逐 marker 的首版口径。
			measured := zfMeasureClusterIndexed(c, partOf[strings.ToUpper(d)], attachIdx)
			g := zfGroupFromCluster(c, pinCount[strings.ToUpper(d)], measured)
			g.Measured = measured
			groups = append(groups, g)
			zfGrow(&raw, &hasRaw, c.Box)
		}
		if len(groups) == 0 {
			continue
		}
		// 本区的**有效带高**:有登记说明就按它的渲染高度,没有就用默认带。
		// planZoneFollow 收敛后的框(FrameW/FrameH)与这里的现状框(rawW/rawH)
		// 都走同一个 partitionFrame* 本体,zone-plan 的第一遍框也是它 —— 一把尺。
		zopts := opts
		zopts.NoteBand = schZoneNoteBandHeight(opts.NoteBand, noteSizes[name].H)
		// **「不得变差」门**(2026-08-20 真机):收敛在大符号单件组上是负优化 ——
		// esp32s3_wroom1_module 433×541 → 244×767,宽收了 189 而高涨了 226,
		// 越过可用高 765 → phase B blocked,而不收敛本来排得下。门按**可排布性**
		// (不是面积)逐区判:原形可排而收敛不可排就保留原形,理由挂进 Mode。
		//
		// **域是 phase A 的输入,不只是门的输入**(2026-08-20 第二笔真机取证):
		// 收敛给一个区选形状时也要看空地长什么样 —— 域盲的 argmin max(w,h) 会把
		// 5 个小无源件排成只进得了左通道的柱子,跟主控区抢同一条道。zfDomainFor
		// 是与 phase B(newZaSearch)同源的那一份域,选形与门共用它。
		plan, ferr := planZoneFollowGated(name, groups, zopts, dom)
		if ferr != nil {
			// 失败也要带出**这一区的端子明细**:phase A 一挂就只剩一行错误、
			// `--json` 连 JSON 都不出(2026-08-26 实测:照着那一行反复试了 4 轮
			// 也定位不到是哪支端子、走的哪条支路)。err 里挂上诊断,调用方
			// (--json)照常序列化,人也能一眼看到每支端子的 kind/net/side/pin。
			return nil, &zoneArrangePhaseAError{Zone: name, Err: ferr,
				Groups: zaDiagGroups(groups)}
		}
		rawW, rawH := zoneArrangeRawFrame(raw, opts, noteSizes[name].H)
		home := [2]float64{(raw.MinX + raw.MaxX) / 2, (raw.MinY + raw.MaxY) / 2}
		zout := zoneArrangeZoneOut{
			Name: name, Mode: plan.Mode, RawW: rawW, RawH: rawH,
			FrameW: plan.FrameW, FrameH: plan.FrameH, Home: home, Groups: plan.Groups,
			Content: plan.Content, Retained: plan.Retained, RetainWhy: plan.RetainWhy,
			Current: partitionFrameRect(raw, opts.TitleBand, zopts.NoteBand),
		}
		zout.ContentOrigin = zaContentOrigin(zout, opts.TitleBand)
		out.Zones = append(out.Zones, zout)
		zz := zaZone{Name: name, W: plan.FrameW, H: plan.FrameH, Home: home}
		if xy, ok := pins[name]; ok {
			xy := xy
			zz.Pin = &xy
		}
		zaZones = append(zaZones, zz)
		replan = append(replan, zaReplan{groups: groups, zopts: zopts})
	}
	if len(zaZones) == 0 {
		return nil, fmt.Errorf("no zone resolved any parts on this page — 认领的件不在本页(place / `doc switch`)")
	}
	out.Unzoned = zaUnzonedParts(out.Zones, comps)
	out.Arrange = zonesArrange(zaZones, *sheet, keepout, opts)
	// ── 整页适配:各区的首选形态合在一起排不下时,换更紧凑的形态重试 ──────────
	// 选形逐区看空页;这里补上「几个区一起看」。从框最大的区开始,按面积从小到大
	// 逐个试它的备选形态,第一个让整页排得下的即采纳;都不行就让它停在最紧凑的
	// 那个,再换下一个区。全部试完仍排不下 → 恢复首选形态,如实报 blocked。
	if !out.Arrange.OK && len(zaZones) > 1 {
		order := make([]int, len(zaZones))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool {
			return zaZones[order[a]].W*zaZones[order[a]].H > zaZones[order[b]].W*zaZones[order[b]].H
		})
		tryZones := append([]zaZone(nil), zaZones...)
		tryOut := append([]zoneArrangeZoneOut(nil), out.Zones...)
		apply := func(i int, plan zfZonePlan) {
			z := tryOut[i]
			z.Mode, z.FrameW, z.FrameH, z.Groups, z.Content = plan.Mode, plan.FrameW, plan.FrameH, plan.Groups, plan.Content
			z.Retained, z.RetainWhy = false, ""
			z.ContentOrigin = zaContentOrigin(z, opts.TitleBand)
			tryOut[i] = z
			tryZones[i].W, tryZones[i].H = plan.FrameW, plan.FrameH
		}
		// Fast sheet-area lower bound: skip futile backtracking if sum of zone areas
		// already exceeds usable sheet area (minus keepout).
		usableArea := (dom.R - dom.L) * (dom.T - dom.B)
		if dom.Keep != nil {
			kw := minF(dom.Keep.MaxX, dom.R) - maxF(dom.Keep.MinX, dom.L)
			kh := minF(dom.Keep.MaxY, dom.T) - maxF(dom.Keep.MinY, dom.B)
			if kw > 0 && kh > 0 {
				usableArea -= kw * kh
			}
		}
		fitsArea := func(zs []zaZone) bool {
			sum := 0.0
			for _, z := range zs {
				sum += z.W * z.H
			}
			return sum <= usableArea+1e-6
		}
		solved := false
	search:
		for _, i := range order {
			var smallest *zfZonePlan
			for alt := 1; ; alt++ {
				plan, ok, aerr := planZoneFollowAlt(tryZones[i].Name, replan[i].groups, replan[i].zopts, dom, alt)
				if aerr != nil || !ok {
					break
				}
				if alt == 1 {
					p := plan
					smallest = &p
				}
				keepZ, keepO := tryZones[i], tryOut[i]
				apply(i, plan)
				if fitsArea(tryZones) {
					if res := zonesArrange(tryZones, *sheet, keepout, opts); res.OK {
						out.Zones, out.Arrange = tryOut, res
						solved = true
						break search
					}
				}
				tryZones[i], tryOut[i] = keepZ, keepO
			}
			if smallest != nil && smallest.FrameW*smallest.FrameH < tryZones[i].W*tryZones[i].H {
				apply(i, *smallest)
			}
		}
		// Joint 2-zone adaptation: when two large zones need complementary aspect ratios
		// (e.g. one narrower + one shorter side-by-side above titleblock), test top-10 pairs.
		if !solved && len(zaZones) >= 2 && len(zaZones) <= 6 {
			i0, i1 := order[0], order[1]
			collectAlts := func(idx int) []zfZonePlan {
				var list []zfZonePlan
				if p0, ok, err := planZoneFollowAlt(zaZones[idx].Name, replan[idx].groups, replan[idx].zopts, dom, 0); err == nil && ok {
					list = append(list, p0)
				}
				for alt := 1; alt <= 12; alt++ {
					p, ok, err := planZoneFollowAlt(zaZones[idx].Name, replan[idx].groups, replan[idx].zopts, dom, alt)
					if err != nil || !ok {
						break
					}
					list = append(list, p)
				}
				return list
			}
			alts0, alts1 := collectAlts(i0), collectAlts(i1)
			pairZ := append([]zaZone(nil), zaZones...)
			pairO := append([]zoneArrangeZoneOut(nil), out.Zones...)
			applyPair := func(dstZ []zaZone, dstO []zoneArrangeZoneOut, idx int, plan zfZonePlan) {
				z := dstO[idx]
				z.Mode, z.FrameW, z.FrameH, z.Groups, z.Content = plan.Mode, plan.FrameW, plan.FrameH, plan.Groups, plan.Content
				z.Retained, z.RetainWhy = false, ""
				z.ContentOrigin = zaContentOrigin(z, opts.TitleBand)
				dstO[idx] = z
				dstZ[idx].W, dstZ[idx].H = plan.FrameW, plan.FrameH
			}
		pairSearch:
			for _, p0 := range alts0 {
				applyPair(pairZ, pairO, i0, p0)
				for _, p1 := range alts1 {
					applyPair(pairZ, pairO, i1, p1)
					if !fitsArea(pairZ) {
						continue
					}
					if res := zonesArrange(pairZ, *sheet, keepout, opts); res.OK {
						out.Zones, out.Arrange = pairO, res
						break pairSearch
					}
				}
			}
		}
	}
	if out.Arrange.OK {
		v := zaValidate(out.Arrange, *sheet, keepout, opts)
		out.Validation = &v
		out.Verdict = "pass"
		if v.SheetOverflow != 0 || v.PartitionOverlap != 0 || v.TitleBlockHits != 0 || v.SheetMarginHits != 0 {
			// 结构上不该发生(求解器与验证器同口径);真发生 = 求解器缺陷,如实报。
			out.Verdict = "blocked"
		}
	} else {
		out.Verdict = "blocked"
	}
	return out, nil
}

func renderZoneArrange(out *zoneArrangeOut, w io.Writer) {
	if out.SheetAssumed {
		fmt.Fprintf(w, "⚠ 本页没有图框图元 —— 按 A4-only 域界假定 1170×825 + 标准图签角规划;图框需人工在 EasyEDA UI 重放(平台无重建 API)\n")
	}
	if err := zaUnzonedRefusal(out.Unzoned); err != nil {
		fmt.Fprintf(w, "⚠ %v\n", err)
	}
	for _, t := range out.Ties {
		how := "留在原位,落位后接回两端"
		if t.Why != "" {
			how += "(" + t.Why + ")"
		}
		if t.Part != "" {
			how = "随所在的区一起摆放(方案里记作 " + t.Part + ")"
		}
		fmt.Fprintf(w, "短接符 (%.0f,%.0f) 连接 %s 与 %s:%s\n", t.At[0], t.At[1], t.Nets[0], t.Nets[1], how)
	}
	for _, d := range out.Decoupled {
		gen := ""
		if d.Generated {
			gen = "(原导线没有网络名,自动命名)"
		}
		if len(d.Aliases) > 0 {
			gen += fmt.Sprintf("(导线上另写有 %s,网表以 %s 为准)", strings.Join(d.Aliases, "、"), d.Net)
		}
		fmt.Fprintf(w, "直连线 %s%s 改用网络端口:%s\n", d.Net, gen, strings.Join(d.Pins, " "))
	}
	fmt.Fprintf(w, "phase A 区内收敛(跟随规则 R1-R5;**域感知选形**:候选先比可排布档位、再比「几条通道装得下」,平局才回到原有紧凑序;「不得变差」门:收敛使本区排不下就保留原形)\n")
	for _, z := range out.Zones {
		mark := " " // 回退必须一眼可见,不许只藏在 Mode 的长句里
		if z.Retained {
			mark = "↩"
		}
		fmt.Fprintf(w, " %s%-8s %-42s 框 %.0f×%.0f → %.0f×%.0f\n",
			mark, z.Name, z.Mode, z.RawW, z.RawH, z.FrameW, z.FrameH)
	}
	if !out.Arrange.OK {
		how := "回退链 + 多层货架已试尽"
		if out.Arrange.Exhausted {
			how = "搜索预算耗尽(未证明无解,但本域界内没搜到)"
		}
		fmt.Fprintf(w, "phase B 落位:blocked —— %s 无处可放,%s:%s\n",
			out.Arrange.Blocked, how, out.Arrange.Tried)
		fmt.Fprintf(w, "verdict: blocked(出路:进一步收敛该区,或 `sch page-new` 拆页 —— A4-only,不建议换纸)\n")
		return
	}
	fmt.Fprintf(w, "phase B 落位(边归属 → 回退链 → 多层货架装箱 + 回溯)\n")
	for _, p := range out.Arrange.Placed {
		fb := ""
		if p.Edge == zaPinnedEdge {
			fmt.Fprintf(w, "  %-8s 固定(预览中拖放)       框 [%.0f,%.0f → %.0f,%.0f]\n",
				p.Name, p.Rect.MinX, p.Rect.MinY, p.Rect.MaxX, p.Rect.MaxY)
			continue
		}
		if p.Edge != p.Chain[0] {
			fb = fmt.Sprintf("(回退,首选 %s)", p.Chain[0])
		}
		if p.Shelf > 0 {
			fb += fmt.Sprintf("(第%d层货架)", p.Shelf+1)
		}
		fmt.Fprintf(w, "  %-8s %s%-18s steps %-4d 框 [%.0f,%.0f → %.0f,%.0f]\n",
			p.Name, p.Edge, fb, p.Steps, p.Rect.MinX, p.Rect.MinY, p.Rect.MaxX, p.Rect.MaxY)
	}
	if out.Validation != nil {
		fmt.Fprintf(w, "validation: sheetOverflow=%d partitionOverlap=%d titleBlockHits=%d sheetMarginHits=%d\n",
			out.Validation.SheetOverflow, out.Validation.PartitionOverlap,
			out.Validation.TitleBlockHits, out.Validation.SheetMarginHits)
	}
	fmt.Fprintf(w, "verdict: %s\n", out.Verdict)
}
