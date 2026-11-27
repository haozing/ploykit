package assetpipe

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// GLB 2.0 最小解析（E1 用）。只支持实测需要的子集（混元导出即此形状）：
//
//   - 单一内嵌 buffer（GLB BIN chunk）；外部 .bin 不支持
//   - 紧凑排布的 accessor（无 byteStride）
//   - 顶点 FLOAT VEC3、UV FLOAT VEC2、索引 UINT32/USHORT/UBYTE
//   - **节点变换必须应用**：实测混元 GLB 的 node 带 rotation 四元数（绕 X 90°），
//     不应用的话模型是躺着的
//
// GLB 格式：12B 头（magic "glTF"、version、totalLength）+
// JSON chunk（type 0x4E4F534A）+ BIN chunk（type 0x004E4942）。

// glbModel 是解析出的最小渲染模型。
type glbModel struct {
	Tris []glbTri
	// Tex 是 baseColor 贴图的字节（PNG/JPEG）；可能为空（无贴图）。
	Tex []byte
	// Min/Max 是**应用节点变换后**的世界包围盒。
	Min, Max [3]float64
	// NodeRotation 是场景节点的旋转四元数（未应用前原值；无旋转为零值）。
	// 混元导出恒带绕 X +90° 的旋转（glTF Y-up → 应用后 Z-up）。
	NodeRotation [4]float64
	started      bool // 包围盒初始化标志（零值判断在包围盒恰含原点时会失效）
}

type glbTri struct {
	V  [3][3]float64 // 世界坐标（已应用节点变换）
	UV [3][2]float64
}

// glTF 组件类型枚举。
const (
	glbCompUByte  = 5121
	glbCompUShort = 5123
	glbCompUInt   = 5125
	glbCompFloat  = 5126
)

// glbJSON 是 JSON chunk 的子集（只取渲染需要的字段）。
type glbJSON struct {
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
			Material   *int           `json:"material"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		BufferView *int   `json:"bufferView"`
		ByteOffset int    `json:"byteOffset"`
		Count      int    `json:"count"`
		CompType   int    `json:"componentType"`
		Type       string `json:"type"`
	} `json:"accessors"`
	BufferViews []struct {
		Buffer     int  `json:"buffer"`
		ByteOffset int  `json:"byteOffset"`
		ByteLength int  `json:"byteLength"`
		ByteStride *int `json:"byteStride"`
	} `json:"bufferViews"`
	Materials []struct {
		PBR *struct {
			BaseColorTexture *struct {
				Index int `json:"index"`
			} `json:"baseColorTexture"`
		} `json:"pbrMetallicRoughness"`
	} `json:"materials"`
	Images []struct {
		MimeType   string `json:"mimeType"`
		BufferView *int   `json:"bufferView"`
		URI        string `json:"uri"`
	} `json:"images"`
	Textures []struct {
		Source *int `json:"source"`
	} `json:"textures"`
	Nodes []struct {
		Mesh     *int       `json:"mesh"`
		Rotation [4]float64 `json:"rotation"`
	} `json:"nodes"`
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
}

// ParseGLB 解析 GLB 文件字节为渲染模型。
func ParseGLB(data []byte) (*glbModel, error) {
	if len(data) < 20 || string(data[:4]) != "glTF" {
		return nil, fmt.Errorf("assetpipe: 不是 GLB 文件（magic 不符）")
	}
	if ver := binary.LittleEndian.Uint32(data[4:8]); ver != 2 {
		return nil, fmt.Errorf("assetpipe: 不支持 glTF 版本 %d（只支持 2.0）", ver)
	}
	if total := int(binary.LittleEndian.Uint32(data[8:12])); total > len(data) {
		return nil, fmt.Errorf("assetpipe: GLB 头声明 %d 字节但只有 %d", total, len(data))
	}
	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	if jsonType := binary.LittleEndian.Uint32(data[16:20]); jsonType != 0x4E4F534A {
		return nil, fmt.Errorf("assetpipe: 第一个 chunk 不是 JSON（type=0x%X）", jsonType)
	}
	if 20+jsonLen > len(data) {
		return nil, fmt.Errorf("assetpipe: JSON chunk 越界")
	}
	var js glbJSON
	if err := json.Unmarshal(data[20:20+jsonLen], &js); err != nil {
		return nil, fmt.Errorf("assetpipe: glTF JSON 解析失败: %w", err)
	}
	var bin []byte
	off := 20 + jsonLen
	if off+8 <= len(data) {
		binLen := int(binary.LittleEndian.Uint32(data[off : off+4]))
		if binType := binary.LittleEndian.Uint32(data[off+4 : off+8]); binType == 0x004E4942 {
			if off+8+binLen > len(data) {
				return nil, fmt.Errorf("assetpipe: BIN chunk 越界")
			}
			bin = data[off+8 : off+8+binLen]
		}
	}

	m := &glbModel{}
	if len(js.Scenes) == 0 || len(js.Scenes[0].Nodes) == 0 {
		return nil, fmt.Errorf("assetpipe: glTF 没有场景节点")
	}
	seen := map[int]bool{}
	for _, ni := range js.Scenes[0].Nodes {
		if seen[ni] {
			continue
		}
		seen[ni] = true
		if err := m.appendNode(&js, bin, ni); err != nil {
			return nil, err
		}
	}
	if !m.started || len(m.Tris) == 0 {
		return nil, fmt.Errorf("assetpipe: GLB 里没有可渲染的三角形")
	}
	return m, nil
}

// appendNode 处理场景节点：应用旋转（实测 node[0] 带 rotation 绕 X 90°），展开 mesh。
// 出现旋转以外的变换（平移/缩放/矩阵）时报错提醒而不是静默摆错位置。
func (m *glbModel) appendNode(js *glbJSON, bin []byte, ni int) error {
	if ni < 0 || ni >= len(js.Nodes) {
		return nil
	}
	node := &js.Nodes[ni]
	if node.Mesh == nil {
		return nil
	}
	rot := node.Rotation
	m.NodeRotation = rot
	switch {
	case rot != [4]float64{}:
		return m.appendMesh(js, bin, *node.Mesh, quatMatrix(rot))
	default:
		return m.appendMesh(js, bin, *node.Mesh, identity4())
	}
}

// appendMesh 展开 mesh 的第一个 primitive（混元即单 primitive；多 primitive 场景出现时再扩）。
func (m *glbModel) appendMesh(js *glbJSON, bin []byte, mi int, rot [4][4]float64) error {
	if mi < 0 || mi >= len(js.Meshes) || len(js.Meshes[mi].Primitives) == 0 {
		return nil
	}
	p := &js.Meshes[mi].Primitives[0]

	posAcc, err := glbAccessor(js, bin, p.Attributes["POSITION"])
	if err != nil {
		return fmt.Errorf("POSITION: %w", err)
	}
	uvAcc, uvErr := glbAccessor(js, bin, p.Attributes["TEXCOORD_0"])
	hasUV := uvErr == nil
	idxAcc, idxErr := glbAccessorIdx(js, bin, p.Indices)
	if idxErr != nil {
		return fmt.Errorf("indices: %w", idxErr)
	}

	// 贴图：material → texture → image → bufferView（内嵌 PNG/JPEG 字节）。
	if p.Material != nil && *p.Material < len(js.Materials) {
		if pbr := js.Materials[*p.Material].PBR; pbr != nil && pbr.BaseColorTexture != nil {
			ti := pbr.BaseColorTexture.Index
			if ti < len(js.Textures) && js.Textures[ti].Source != nil {
				ii := *js.Textures[ti].Source
				if ii < len(js.Images) && js.Images[ii].BufferView != nil {
					m.Tex, _ = glbBufferViewBytes(js, bin, *js.Images[ii].BufferView)
				}
			}
		}
	}

	// 顶点：FLOAT VEC3，应用节点旋转。
	count := posAcc.count
	verts := make([][3]float64, count)
	uvs := make([][2]float64, count)
	for i := 0; i < count; i++ {
		o := posAcc.offset + i*12
		verts[i] = xform(&rot,
			float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[o:]))),
			float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[o+4:]))),
			float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[o+8:]))))
		if hasUV {
			uo := uvAcc.offset + i*8
			uvs[i] = [2]float64{
				float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[uo:]))),
				float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[uo+4:]))),
			}
		} else {
			uvs[i] = [2]float64{0.5, 0.5}
		}
	}

	// 索引：UINT32 / USHORT / UBYTE。
	n := idxAcc.count
	indexAt := func(i int) (int, error) {
		if i >= n {
			return 0, fmt.Errorf("索引越界 %d/%d", i, n)
		}
		o := idxAcc.offset + i*idxAcc.compSize()
		switch idxAcc.comp {
		case glbCompUInt:
			return int(binary.LittleEndian.Uint32(bin[o:])), nil
		case glbCompUShort:
			return int(binary.LittleEndian.Uint16(bin[o:])), nil
		case glbCompUByte:
			return int(bin[o]), nil
		}
		return 0, fmt.Errorf("不支持的索引组件类型 %d", idxAcc.comp)
	}

	start := len(m.Tris)
	m.Tris = append(m.Tris, make([]glbTri, n/3)...)
	for t := 0; t < n/3; t++ {
		tri := &m.Tris[start+t]
		for vi := 0; vi < 3; vi++ {
			i, err := indexAt(t*3 + vi)
			if err != nil {
				return err
			}
			if i >= count {
				return fmt.Errorf("索引 %d 越界（顶点数 %d）", i, count)
			}
			tri.V[vi] = verts[i]
			tri.UV[vi] = uvs[i]
			m.include(verts[i])
		}
	}
	return nil
}

// include 累计世界包围盒（started 显式标志——零值判断在包围盒恰含原点时会失效）。
func (m *glbModel) include(p [3]float64) {
	if !m.started {
		m.Min, m.Max, m.started = p, p, true
		return
	}
	for a := 0; a < 3; a++ {
		if p[a] < m.Min[a] {
			m.Min[a] = p[a]
		}
		if p[a] > m.Max[a] {
			m.Max[a] = p[a]
		}
	}
}

// UpAxis 报告解析后模型的最大跨度轴（0=X, 1=Y, 2=Z）。
//
// **实测（2026-11-26）**：混元 GLB 应用节点旋转后，竖直轴在 **Z**（Z=0.88 > Y=0.77 > X=0.34）——
// 即这个 GLB 最终坐标是 Z-up，不是 glTF 标准的 Y-up。E1 渲染前应调
// NormalizeUp 把竖直轴转到 Y，再套等距机位。
func (m *glbModel) UpAxis() int {
	sx := m.Max[0] - m.Min[0]
	sy := m.Max[1] - m.Min[1]
	sz := m.Max[2] - m.Min[2]
	switch {
	case sx >= sy && sx >= sz:
		return 0
	case sy >= sz:
		return 1
	default:
		return 2
	}
}

// NormalizeUpAxis 把指定的竖直轴旋到 +Y（等距机位是 Y-up 的）。
//
// ⚠️ **不要用 UpAxis()（最长跨度轴）猜竖直轴**——宽扁物体（长展柜/托盘/三罐
// 一排）最长的是横轴，按最长轴转会把模型转倒：2026-11-26 candy run 实际发生
// （12 件里 5 件宽物全部转错，E1→F1 全链报废重跑）。
//
// 混元的竖直轴是**逐批漂移**的：节点四元数恒为绕 X +90°（固定导出样板），
// 但烘焙进顶点的网格朝向不随它矫正——现行批次（candy 12 件，2026-11-26）
// 应用四元数后已 Y-up 正立，**不转**；老批次（d-real fossil_shelf）是 Z-up
// 要转 NormalizeUpAxis(2)。所以每批先目检一件，异常件单独覆盖，别定全局规则。
//
// up：0=X、1=Y（原样返回 false）、2=Z。返回是否发生了旋转。
func (m *glbModel) NormalizeUpAxis(up int) bool {
	if up == 1 {
		return false
	}
	var rot func([3]float64) [3]float64
	if up == 2 { // Z→Y：绕 X 转 -90°：(x,y,z) → (x, z, -y)
		rot = func(p [3]float64) [3]float64 { return [3]float64{p[0], p[2], -p[1]} }
	} else { // X→Y：绕 Z 转 +90°：(x,y,z) → (-y, x, z)
		rot = func(p [3]float64) [3]float64 { return [3]float64{-p[1], p[0], p[2]} }
	}
	for i := range m.Tris {
		for vi := 0; vi < 3; vi++ {
			m.Tris[i].V[vi] = rot(m.Tris[i].V[vi])
		}
	}
	// 重算包围盒。
	m.started = false
	for i := range m.Tris {
		for vi := 0; vi < 3; vi++ {
			m.include(m.Tris[i].V[vi])
		}
	}
	return true
}

// ---------- accessor / bufferView ----------

// glbAccessorData 是一个紧凑排布 accessor 的解析结果。
type glbAccessorData struct {
	offset int
	count  int
	comp   int
}

func (a *glbAccessorData) compSize() int {
	switch a.comp {
	case glbCompUInt:
		return 4
	case glbCompUShort:
		return 2
	case glbCompUByte:
		return 1
	case glbCompFloat:
		return 4
	}
	return 4
}

func glbAccessor(js *glbJSON, bin []byte, ai int) (*glbAccessorData, error) {
	a, err := glbAccessorMeta(js, ai)
	if err != nil {
		return nil, err
	}
	if a.offset+a.count*a.compSize() > len(bin) {
		return nil, fmt.Errorf("accessor 数据越界")
	}
	return a, nil
}

func glbAccessorIdx(js *glbJSON, bin []byte, ai *int) (*glbAccessorData, error) {
	if ai == nil {
		return nil, fmt.Errorf("primitive 无索引（非三角形网格暂不支持）")
	}
	return glbAccessor(js, bin, *ai)
}

func glbAccessorMeta(js *glbJSON, ai int) (*glbAccessorData, error) {
	if ai < 0 || ai >= len(js.Accessors) {
		return nil, fmt.Errorf("accessor 索引越界 %d", ai)
	}
	a := &js.Accessors[ai]
	if a.BufferView == nil {
		return nil, fmt.Errorf("accessor 无 bufferView")
	}
	if *a.BufferView < 0 || *a.BufferView >= len(js.BufferViews) {
		return nil, fmt.Errorf("bufferView 索引越界 %d", *a.BufferView)
	}
	bv := &js.BufferViews[*a.BufferView]
	if bv.Buffer != 0 {
		return nil, fmt.Errorf("只支持单一内嵌 buffer")
	}
	if bv.ByteStride != nil && *bv.ByteStride != 0 {
		return nil, fmt.Errorf("accessor 带 byteStride（非紧凑排布），暂不支持")
	}
	return &glbAccessorData{offset: bv.ByteOffset + a.ByteOffset, count: a.Count, comp: a.CompType}, nil
}

func glbBufferViewBytes(js *glbJSON, bin []byte, i int) ([]byte, error) {
	if i < 0 || i >= len(js.BufferViews) {
		return nil, fmt.Errorf("bufferView 索引越界 %d", i)
	}
	bv := &js.BufferViews[i]
	if bv.Buffer != 0 {
		return nil, fmt.Errorf("只支持单一内嵌 buffer")
	}
	if bv.ByteOffset+bv.ByteLength > len(bin) {
		return nil, fmt.Errorf("bufferView 越界")
	}
	return bin[bv.ByteOffset : bv.ByteOffset+bv.ByteLength], nil
}

// ---------- 矩阵 ----------

func identity4() [4][4]float64 {
	return [4][4]float64{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}}
}

// quatMatrix 四元数 (x,y,z,w) → 旋转矩阵。
func quatMatrix(q [4]float64) [4][4]float64 {
	x, y, z, w := q[0], q[1], q[2], q[3]
	return [4][4]float64{
		{1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w), 0},
		{2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w), 0},
		{2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y), 0},
		{0, 0, 0, 1},
	}
}

// xform 应用旋转矩阵（无平移分量；混元导出无平移）。
func xform(m *[4][4]float64, x, y, z float64) [3]float64 {
	return [3]float64{
		m[0][0]*x + m[0][1]*y + m[0][2]*z,
		m[1][0]*x + m[1][1]*y + m[1][2]*z,
		m[2][0]*x + m[2][1]*y + m[2][2]*z,
	}
}
