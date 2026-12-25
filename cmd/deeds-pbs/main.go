package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/kyonshi0104/deeds-pbs-cli/internal/builder"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/catalog"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/netlist"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/pbs"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/sim"
	"github.com/kyonshi0104/deeds-pbs-cli/internal/validate"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	cmd := os.Args[1]
	args := reorderFlags(os.Args[2:])

	var err error
	switch cmd {
	case "inspect":
		err = cmdInspect(args)
	case "dump":
		err = cmdDump(args)
	case "pack":
		err = cmdPack(args)
	case "build":
		err = cmdBuild(args)
	case "validate":
		err = cmdValidate(args)
	case "sim":
		err = cmdSim(args)
	case "catalog":
		err = cmdCatalog(args)
	case "extract-pins":
		err = cmdExtractPins(args)
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// reorderFlags moves flags before positional args so Go's flag.FlagSet accepts both
// `cmd -o out in` and `cmd in -o out`.
func reorderFlags(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			// Flags that take a value (when not using -flag=val and not known booleans)
			if !strings.Contains(a, "=") && a != "--json" && a != "-json" && a != "--truth-table" && a != "-truth-table" && a != "--pins-info" && a != "-pins-info" && a != "-h" && a != "--help" {
				if i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func usage() {
	fmt.Print(`deeds-pbs - Unofficial CLI for Deeds-DcS .pbs circuit files

Usage:
  deeds-pbs <command> [flags] [args]

Commands:
  inspect   <file.pbs> [--json]                  Show circuit components and extracted netlist
  dump      <file.pbs> [-o out.json]             Dump lossless Raw JSON representation
  pack      <raw.json> -o <out.pbs>              Pack Raw JSON back into binary .pbs
  build        <spec.json> -o <out.pbs> [--pins p.json] Build a new .pbs from a high-level netlist JSON
  extract-pins <wired.pbs> [-o pins.json]               Extract pin numbers & (dx,dy) offsets from wired .pbs
  validate     <file.pbs> [--json]                      Check bidirectional links and wire integrity
  sim       <file.pbs> [--truth-table | --in A=0,B=1]  Simulate combinational circuit
  catalog      [--category <cat>] [--pins-info] [--json] List known component type IDs (or pin/bbox info)
`)
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: deeds-pbs inspect <file.pbs> [--json]")
	}
	c, err := pbs.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	g := netlist.Extract(c)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(g)
	}
	fmt.Printf("Version:    %s\n", c.Version)
	fmt.Printf("Objects:    %d total (%d components)\n", len(c.Objects), len(g.Components))
	fmt.Printf("Nets:       %d\n\n", len(g.Nets))
	fmt.Println("Components:")
	for _, o := range g.Components {
		extra := ""
		if bit, ok := o.TapBit(); ok {
			extra = fmt.Sprintf(" tap_bit=%d", bit)
		}
		fmt.Printf("  0x%04x  %-28s  pos=(%3d,%3d)  ori=%d  label=%q%s\n",
			o.ID, o.TypeName, o.X1, o.Y1, o.Orient, o.Label, extra)
	}
	if len(g.Nets) > 0 {
		fmt.Println("\nNets:")
		for _, n := range g.Nets {
			parts := make([]string, len(n.Terminals))
			for i, t := range n.Terminals {
				parts[i] = netlist.FormatTerminal(t)
			}
			fmt.Printf("  net#%d: %s\n", n.ID, strings.Join(parts, " <-> "))
		}
	}
	return nil
}

func cmdDump(args []string) error {
	fs := flag.NewFlagSet("dump", flag.ContinueOnError)
	outPath := fs.String("o", "", "output JSON path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: deeds-pbs dump <file.pbs> [-o out.json]")
	}
	c, err := pbs.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if *outPath == "" {
		_, err = os.Stdout.Write(append(b, '\n'))
		return err
	}
	return os.WriteFile(*outPath, append(b, '\n'), 0644)
}

func cmdPack(args []string) error {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	outPath := fs.String("o", "", "output .pbs path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 || *outPath == "" {
		return fmt.Errorf("usage: deeds-pbs pack <raw.json> -o <out.pbs>")
	}
	raw, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var c pbs.Circuit
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if err := pbs.WriteFile(*outPath, &c); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (%d objects, V=%s)\n", *outPath, len(c.Objects), c.Version)
	return nil
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	outPath := fs.String("o", "", "output .pbs path")
	pinsPath := fs.String("pins", "", "optional extra pins.json to merge")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 || *outPath == "" {
		return fmt.Errorf("usage: deeds-pbs build <spec.json> -o <out.pbs> [--pins pins.json]")
	}
	if *pinsPath != "" {
		pb, err := os.ReadFile(*pinsPath)
		if err != nil {
			return err
		}
		if err := catalog.Default().LoadPinsJSON(pb); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var spec builder.CircuitSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	c, err := builder.Build(&spec)
	if err != nil {
		return err
	}
	issues := validate.Check(c)
	if len(issues) > 0 {
		for _, is := range issues {
			fmt.Fprintf(os.Stderr, "[%s] 0x%04x: %s\n", is.Severity, is.ObjectID, is.Message)
		}
		return fmt.Errorf("generated circuit failed validation (%d issues)", len(issues))
	}
	if err := pbs.WriteFile(*outPath, c); err != nil {
		return err
	}
	fmt.Printf("Built %s (%d objects, V=%s, validation OK)\n", *outPath, len(c.Objects), c.Version)
	return nil
}

func cmdValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: deeds-pbs validate <file.pbs> [--json]")
	}
	c, err := pbs.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	issues := validate.Check(c)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(issues)
	}
	if len(issues) == 0 {
		fmt.Printf("OK: %s (%d objects, 0 issues)\n", fs.Arg(0), len(c.Objects))
		return nil
	}
	for _, is := range issues {
		fmt.Printf("[%s] 0x%04x: %s\n", is.Severity, is.ObjectID, is.Message)
	}
	return fmt.Errorf("validation found %d issue(s)", len(issues))
}

func cmdSim(args []string) error {
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	tt := fs.Bool("truth-table", false, "print full truth table")
	inStr := fs.String("in", "", "comma-separated inputs, e.g. A=0,B=1")
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: deeds-pbs sim <file.pbs> [--truth-table | --in A=0,B=1]")
	}
	c, err := pbs.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}

	if *tt || *inStr == "" {
		inNames, outNames, rows, err := sim.TruthTable(c)
		if err != nil {
			return err
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(rows)
		}
		fmt.Printf("%s | %s\n", strings.Join(inNames, " "), strings.Join(outNames, " "))
		fmt.Println(strings.Repeat("-", len(inNames)*2+len(outNames)*2+3))
		for _, r := range rows {
			ins := make([]string, len(inNames))
			for i, n := range inNames {
				ins[i] = strconv.Itoa(r.Inputs[n])
			}
			outs := make([]string, len(outNames))
			for i, n := range outNames {
				outs[i] = strconv.Itoa(r.Outputs[n])
			}
			fmt.Printf("%s | %s\n", strings.Join(ins, " "), strings.Join(outs, " "))
		}
		return nil
	}

	inMap := make(map[string]int)
	for _, pair := range strings.Split(*inStr, ",") {
		kv := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(kv) != 2 {
			return fmt.Errorf("invalid input spec %q (expected NAME=0|1)", pair)
		}
		v, err := strconv.Atoi(strings.TrimSpace(kv[1]))
		if err != nil {
			return fmt.Errorf("invalid value for %q: %w", kv[0], err)
		}
		inMap[strings.TrimSpace(kv[0])] = v
	}
	out, err := sim.SimulateCombinational(c, inMap)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	keys := make([]string, 0, len(out))
	for k := range out {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%s = %d\n", k, out[k])
	}
	return nil
}

func cmdCatalog(args []string) error {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	catFilter := fs.String("category", "", "filter by category (gate, input, output, comb, arith, ff, wiring)")
	pinsInfo := fs.Bool("pins-info", false, "show registered pin layouts and bounding boxes")
	asJSON := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cat := catalog.Default()
	if *pinsInfo {
		type infoEntry struct {
			TypeID string              `json:"type_id"`
			Name   string              `json:"name"`
			BBox   catalog.Rect        `json:"bbox_orient0"`
			Pins   []catalog.PinOffset `json:"pins_orient0"`
		}
		all := cat.AllPins()
		keys := make([]string, 0, len(all))
		for k := range all {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]infoEntry, 0, len(keys))
		for _, k := range keys {
			var id uint16
			_, _ = fmt.Sscanf(k, "0x%x", &id)
			e, _ := cat.Lookup(id)
			if *catFilter != "" && e.Category != *catFilter {
				continue
			}
			out = append(out, infoEntry{
				TypeID: k,
				Name:   cat.Name(id),
				BBox:   catalog.BoundingBox(id, 0),
				Pins:   all[k],
			})
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(out)
		}
		for _, it := range out {
			fmt.Printf("%s  %-22s  bbox=[%d..%d, %d..%d]  pins=%d\n",
				it.TypeID, it.Name, it.BBox.MinX, it.BBox.MaxX, it.BBox.MinY, it.BBox.MaxY, len(it.Pins))
		}
		return nil
	}

	keys := make([]string, 0, len(cat.Types))
	for k := range cat.Types {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := cat.Types[k]
		if *catFilter != "" && e.Category != *catFilter {
			continue
		}
		fmt.Printf("%s  %-8s  %s\n", k, e.Category, e.Name)
	}
	return nil
}

func cmdExtractPins(args []string) error {
	fs := flag.NewFlagSet("extract-pins", flag.ContinueOnError)
	outPath := fs.String("o", "", "write extracted pins JSON to file (default stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: deeds-pbs extract-pins <wired.pbs> [-o pins.json]")
	}
	c, err := pbs.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	byID := c.ByID()
	extracted := make(map[string]map[int32]catalog.PinOffset)

	for _, o := range c.Objects {
		if o.TypeID == pbs.TypeWire || o.TypeID == pbs.TypeBusWire || pbs.IsJunction(o.TypeID) {
			continue
		}
		if len(o.Pins) == 0 {
			continue
		}
		key := fmt.Sprintf("0x%04x", o.TypeID)
		if extracted[key] == nil {
			extracted[key] = make(map[int32]catalog.PinOffset)
		}
		for _, p := range o.Pins {
			remote, ok := byID[p.RemoteID]
			if !ok {
				continue
			}
			if remote.TypeID != pbs.TypeWire && remote.TypeID != pbs.TypeBusWire {
				continue
			}
			var wx, wy int32
			if p.RemotePin == 1 {
				wx, wy = remote.X1, remote.Y1
			} else {
				wx, wy = remote.X2, remote.Y2
			}
			dx, dy := catalog.UnrotateOffset(wx-o.X1, wy-o.Y1, o.Orient)
			// Check reverse pointer on wire to detect Flags == 0x04 (input pin)
			isIn := false
			for _, rp := range remote.Pins {
				if rp.RemoteID == o.ID && int32(rp.RemotePin) == p.LocalPin {
					isIn = (rp.Flags & 0x04) != 0
					break
				}
			}
			lbl := fmt.Sprintf("pin%d", p.LocalPin)
			if !isIn && p.LocalPin == 0 {
				lbl = "out"
			}
			extracted[key][p.LocalPin] = catalog.PinOffset{
				Pin:   p.LocalPin,
				DX:    dx,
				DY:    dy,
				IsIn:  isIn,
				IsBus: remote.TypeID == pbs.TypeBusWire,
				Label: lbl,
			}
		}
	}

	result := make(map[string][]catalog.PinOffset, len(extracted))
	for k, pmap := range extracted {
		list := make([]catalog.PinOffset, 0, len(pmap))
		for _, po := range pmap {
			list = append(list, po)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Pin < list[j].Pin })
		result[k] = list
	}

	b, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if *outPath == "" {
		_, err = os.Stdout.Write(append(b, '\n'))
		return err
	}
	return os.WriteFile(*outPath, append(b, '\n'), 0644)
}
