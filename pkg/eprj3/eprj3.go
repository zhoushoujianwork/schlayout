// Package eprj3 implements a zero-dependency Pure Go reader and inspector for
// EasyEDA Pro folder-based .eprj3 projects and line-delimited .esch2 schematics.
package eprj3

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ProjectInfo summarizes an EasyEDA Pro .eprj3 folder project read directly from disk.
type ProjectInfo struct {
	Name         string       `json:"name"`
	Format       string       `json:"format"`
	RootDir      string       `json:"rootDir"`
	ManifestPath string       `json:"manifestPath"`
	CreatedAt    string       `json:"createdAt,omitempty"`
	UpdatedAt    string       `json:"updatedAt,omitempty"`
	Pages        []PageInfo   `json:"pages"`
	PCBs         []string     `json:"pcbs,omitempty"`
	Panels       []string     `json:"panels,omitempty"`
}

// PageInfo summarizes a single .esch2 schematic page inside an .eprj3 folder.
type PageInfo struct {
	Schematic      string   `json:"schematic"`
	Page           string   `json:"page"`
	RelPath        string   `json:"relPath"`
	DocUUID        string   `json:"docUuid,omitempty"`
	EditVersion    string   `json:"editVersion,omitempty"`
	SymbolCount    int      `json:"symbolCount"`
	ComponentCount int      `json:"componentCount"`
	WireCount      int      `json:"wireCount"`
	Designators    []string `json:"designators,omitempty"`
}

type manifestRaw struct {
	Name      string `json:"name"`
	Format    string `json:"format"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// ResolveProject resolves either an .eprj3 folder path or a <name>.eprj3 manifest
// file path to (rootDir, manifestPath).
func ResolveProject(input string) (rootDir, manifestPath string, err error) {
	abs, err := filepath.Abs(input)
	if err != nil {
		return "", "", fmt.Errorf("resolve path: %w", err)
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", "", fmt.Errorf("stat %q: %w", input, err)
	}
	if !st.IsDir() {
		if strings.HasSuffix(strings.ToLower(abs), ".eprj3") {
			return filepath.Dir(abs), abs, nil
		}
		return "", "", fmt.Errorf("%q is not an .eprj3 project folder or manifest file", input)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return "", "", fmt.Errorf("read dir %q: %w", abs, err)
	}
	var matches []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".eprj3") {
			matches = append(matches, filepath.Join(abs, e.Name()))
		}
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return "", "", fmt.Errorf("no .eprj3 manifest found inside %q", abs)
	}
	return abs, matches[0], nil
}

// Inspect reads an .eprj3 folder project directly from disk without requiring
// EasyEDA Pro to be installed or running.
func Inspect(input string) (*ProjectInfo, error) {
	rootDir, manifestPath, err := ResolveProject(input)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest %q: %w", manifestPath, err)
	}
	var m manifestRaw
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %q: %w", manifestPath, err)
	}
	info := &ProjectInfo{
		Name:         m.Name,
		Format:       m.Format,
		RootDir:      rootDir,
		ManifestPath: manifestPath,
		CreatedAt:    m.CreatedAt,
		UpdatedAt:    m.UpdatedAt,
	}
	if info.Name == "" {
		info.Name = strings.TrimSuffix(filepath.Base(manifestPath), filepath.Ext(manifestPath))
	}

	// Scan sch/*/*.esch2
	schRoot := filepath.Join(rootDir, "sch")
	if st, err := os.Stat(schRoot); err == nil && st.IsDir() {
		_ = filepath.WalkDir(schRoot, func(p string, d os.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".esch2") {
				return nil
			}
			rel, _ := filepath.Rel(rootDir, p)
			schName := filepath.Base(filepath.Dir(p))
			pageName := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			pi, perr := inspectEsch2(p, filepath.ToSlash(rel), schName, pageName)
			if perr != nil {
				return perr
			}
			info.Pages = append(info.Pages, pi)
			return nil
		})
	}
	sort.Slice(info.Pages, func(i, j int) bool {
		if info.Pages[i].Schematic != info.Pages[j].Schematic {
			return info.Pages[i].Schematic < info.Pages[j].Schematic
		}
		return info.Pages[i].Page < info.Pages[j].Page
	})

	// Scan pcb/*.epcb2 and panel/*.epan2
	for _, spec := range []struct {
		dir string
		ext string
		dst *[]string
	}{
		{"pcb", ".epcb2", &info.PCBs},
		{"panel", ".epan2", &info.Panels},
	} {
		sub := filepath.Join(rootDir, spec.dir)
		if entries, err := os.ReadDir(sub); err == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), spec.ext) {
					*spec.dst = append(*spec.dst, filepath.ToSlash(filepath.Join(spec.dir, e.Name())))
				}
			}
			sort.Strings(*spec.dst)
		}
	}
	return info, nil
}

type recordHeader struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type docHeadBody struct {
	DocType     string `json:"docType"`
	UUID        string `json:"uuid"`
	EditVersion string `json:"editVersion"`
}

type attrBody struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

func inspectEsch2(path, relPath, schematic, page string) (PageInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return PageInfo{}, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	pi := PageInfo{
		Schematic: schematic,
		Page:      page,
		RelPath:   relPath,
	}

	sc := bufio.NewScanner(f)
	// Support large embedded BLOB/SVG lines up to 16 MB.
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)

	curDocType := ""
	liveComps := map[string]bool{}
	liveWires := map[string]bool{}
	liveDesig := map[string]string{}

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		sep := strings.Index(line, "||")
		if sep < 0 {
			continue
		}
		hdrRaw := line[:sep]
		bodyRaw := strings.TrimSuffix(line[sep+2:], "|")

		var hdr recordHeader
		if err := json.Unmarshal([]byte(hdrRaw), &hdr); err != nil {
			continue
		}
		if hdr.Type == "DOCHEAD" {
			var dh docHeadBody
			if bodyRaw != "" && json.Unmarshal([]byte(bodyRaw), &dh) == nil {
				curDocType = dh.DocType
				switch dh.DocType {
				case "SYMBOL":
					pi.SymbolCount++
				case "SCH_PAGE":
					pi.DocUUID = dh.UUID
					pi.EditVersion = dh.EditVersion
				}
			}
			continue
		}
		if curDocType != "SCH_PAGE" {
			continue
		}

		// Empty body acts as a tombstone deleting an earlier record with the same ID.
		switch hdr.Type {
		case "COMPONENT":
			if bodyRaw == "" {
				delete(liveComps, hdr.ID)
			} else {
				liveComps[hdr.ID] = true
			}
		case "WIRE":
			if bodyRaw == "" {
				delete(liveWires, hdr.ID)
			} else {
				liveWires[hdr.ID] = true
			}
		case "ATTR":
			if bodyRaw == "" {
				delete(liveDesig, hdr.ID)
				continue
			}
			var ab attrBody
			if json.Unmarshal([]byte(bodyRaw), &ab) == nil && ab.Key == "Designator" {
				if v, ok := ab.Value.(string); ok {
					v = strings.TrimSpace(v)
					if v != "" && !strings.HasPrefix(v, "=") {
						liveDesig[hdr.ID] = v
					}
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return PageInfo{}, fmt.Errorf("scan %q: %w", path, err)
	}

	pi.ComponentCount = len(liveComps)
	pi.WireCount = len(liveWires)
	seenD := map[string]bool{}
	for _, d := range liveDesig {
		if !seenD[d] {
			seenD[d] = true
			pi.Designators = append(pi.Designators, d)
		}
	}
	sort.Strings(pi.Designators)
	return pi, nil
}
