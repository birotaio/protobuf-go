package protojson

import (
	"sync"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Keep in sync with the `embed` extension of cmd/protoc-gen-go/protofif/protofif.proto,
// which cannot be imported here without pulling its bson/pg dependencies into protojson.
const (
	protofifEmbedFieldNumber = 65003
	protofifEmbedFullName    = "protofif.embed"
)

var embedFieldCache sync.Map // protoreflect.FieldDescriptor -> bool

// isEmbedField reports whether fd is flattened into its parent JSON object,
// mirroring encoding/json on the anonymous Go struct field generated for (protofif.embed).
func isEmbedField(fd protoreflect.FieldDescriptor) bool {
	if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() || fd.ContainingOneof() != nil {
		return false
	}
	if v, ok := embedFieldCache.Load(fd); ok {
		return v.(bool)
	}
	embed := hasEmbedOption(fd) && wellKnownTypeMarshaler(fd.Message().FullName()) == nil
	embedFieldCache.Store(fd, embed)
	return embed
}

func hasEmbedOption(fd protoreflect.FieldDescriptor) bool {
	opts := fd.Options()
	if opts == nil {
		return false
	}
	m := opts.ProtoReflect()
	if !m.IsValid() {
		return false
	}

	embed := false
	m.Range(func(xd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if xd.IsExtension() && xd.Number() == protofifEmbedFieldNumber && xd.FullName() == protofifEmbedFullName {
			embed = v.Bool()
			return false
		}
		return true
	})
	if embed {
		return true
	}

	// The extension stays in the unknown fields when protofif is not linked in the binary.
	b := m.GetUnknown()
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return false
		}
		b = b[n:]
		if num == protofifEmbedFieldNumber && typ == protowire.VarintType {
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return false
			}
			embed = v != 0
			b = b[n:]
			continue
		}
		n = protowire.ConsumeFieldValue(num, typ, b)
		if n < 0 {
			return false
		}
		b = b[n:]
	}
	return embed
}

// embedPath locates a field promoted from embedded messages: path holds the embed
// fields to traverse from the root message, leaf the promoted field itself.
type embedPath struct {
	path []protoreflect.FieldDescriptor
	leaf protoreflect.FieldDescriptor
}

type embedPlan struct {
	byJSONName map[string]embedPath
	byTextName map[string]embedPath
}

func (p *embedPlan) lookup(name string, useProtoNames bool) (embedPath, bool) {
	if useProtoNames {
		e, ok := p.byTextName[name]
		return e, ok
	}
	e, ok := p.byJSONName[name]
	return e, ok
}

// promotes reports whether leaf, reached through the embed fields path, is the field
// that owns its JSON name in the root message.
func (p *embedPlan) promotes(name string, useProtoNames bool, path []protoreflect.FieldDescriptor, leaf protoreflect.FieldDescriptor) bool {
	e, ok := p.lookup(name, useProtoNames)
	if !ok || e.leaf.FullName() != leaf.FullName() || len(e.path) != len(path) {
		return false
	}
	for i := range path {
		if e.path[i].FullName() != path[i].FullName() {
			return false
		}
	}
	return true
}

var embedPlanCache sync.Map // protoreflect.MessageDescriptor -> *embedPlan

// embedPlanFor resolves the promoted fields of md with the encoding/json rules for
// anonymous struct fields: the shallowest field wins, and names declared more than
// once at that depth are dropped. Returns nil when md has no embed field.
func embedPlanFor(md protoreflect.MessageDescriptor) *embedPlan {
	if v, ok := embedPlanCache.Load(md); ok {
		return v.(*embedPlan)
	}
	plan := buildEmbedPlan(md)
	embedPlanCache.Store(md, plan)
	return plan
}

func buildEmbedPlan(md protoreflect.MessageDescriptor) *embedPlan {
	type level struct {
		md   protoreflect.MessageDescriptor
		path []protoreflect.FieldDescriptor
	}

	var current []level
	fds := md.Fields()
	for i := 0; i < fds.Len(); i++ {
		if fd := fds.Get(i); isEmbedField(fd) {
			current = append(current, level{md: fd.Message(), path: []protoreflect.FieldDescriptor{fd}})
		}
	}
	if len(current) == 0 {
		return nil
	}

	plan := &embedPlan{byJSONName: map[string]embedPath{}, byTextName: map[string]embedPath{}}
	claimedJSON := map[string]bool{}
	claimedText := map[string]bool{}
	for i := 0; i < fds.Len(); i++ {
		if fd := fds.Get(i); !isEmbedField(fd) {
			claimedJSON[fd.JSONName()] = true
			claimedText[fd.TextName()] = true
		}
	}

	visited := map[protoreflect.FullName]bool{md.FullName(): true}
	for len(current) > 0 {
		depthJSON := map[string][]embedPath{}
		depthText := map[string][]embedPath{}
		var next []level
		for _, l := range current {
			if visited[l.md.FullName()] {
				continue
			}
			visited[l.md.FullName()] = true

			lfds := l.md.Fields()
			for i := 0; i < lfds.Len(); i++ {
				fd := lfds.Get(i)
				if isEmbedField(fd) {
					next = append(next, level{md: fd.Message(), path: append(append([]protoreflect.FieldDescriptor{}, l.path...), fd)})
					continue
				}
				e := embedPath{path: l.path, leaf: fd}
				depthJSON[fd.JSONName()] = append(depthJSON[fd.JSONName()], e)
				depthText[fd.TextName()] = append(depthText[fd.TextName()], e)
			}
		}
		resolveEmbedDepth(depthJSON, claimedJSON, plan.byJSONName)
		resolveEmbedDepth(depthText, claimedText, plan.byTextName)
		current = next
	}
	return plan
}

func resolveEmbedDepth(candidates map[string][]embedPath, claimed map[string]bool, out map[string]embedPath) {
	for name, entries := range candidates {
		if claimed[name] {
			continue
		}
		claimed[name] = true
		if len(entries) == 1 {
			out[name] = entries[0]
		}
	}
}
