package protojson_test

import (
	"encoding/json"
	"testing"

	"google.golang.org/protobuf/cmd/protoc-gen-go/protofif"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"
)

func embedOptions() *descriptorpb.FieldOptions {
	opts := &descriptorpb.FieldOptions{}
	proto.SetExtension(opts, protofif.E_Embed, true)
	return opts
}

// unregisteredEmbedOptions carries the option as unknown bytes, as seen by a binary
// that does not link the protofif package.
func unregisteredEmbedOptions() *descriptorpb.FieldOptions {
	opts := &descriptorpb.FieldOptions{}
	b := protowire.AppendTag(nil, 65003, protowire.VarintType)
	b = protowire.AppendVarint(b, 1)
	opts.ProtoReflect().SetUnknown(b)
	return opts
}

func scalarField(name string, number int32) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
	}
}

func messageField(name string, number int32, typeName string, opts *descriptorpb.FieldOptions) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:     proto.String(name),
		Number:   proto.Int32(number),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(typeName),
		Options:  opts,
	}
}

type embedFixture struct {
	types   *protoregistry.Types
	vehicle protoreflect.MessageDescriptor
	base    protoreflect.MessageDescriptor
	meta    protoreflect.MessageDescriptor
	extra   protoreflect.MessageDescriptor
}

func newEmbedFixture(t *testing.T) embedFixture {
	t.Helper()

	fdp := &descriptorpb.FileDescriptorProto{
		Name:    proto.String("embed_test.proto"),
		Package: proto.String("embedtest"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Meta"),
				Field: []*descriptorpb.FieldDescriptorProto{
					scalarField("created_at", 1),
					scalarField("dup", 2),
				},
			},
			{
				Name: proto.String("Base"),
				Field: []*descriptorpb.FieldDescriptorProto{
					scalarField("area_id", 1),
					scalarField("name", 2),
					messageField("meta", 3, ".embedtest.Meta", embedOptions()),
					scalarField("label", 4),
				},
			},
			{
				Name: proto.String("Extra"),
				Field: []*descriptorpb.FieldDescriptorProto{
					scalarField("dup", 1),
					scalarField("label", 2),
				},
			},
			{
				Name: proto.String("Vehicle"),
				Field: []*descriptorpb.FieldDescriptorProto{
					messageField("entity_base", 1, ".embedtest.Base", embedOptions()),
					scalarField("id", 2),
					scalarField("name", 3),
					messageField("extra", 4, ".embedtest.Extra", unregisteredEmbedOptions()),
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}

	types := &protoregistry.Types{}
	msgs := fd.Messages()
	for i := 0; i < msgs.Len(); i++ {
		if err := types.RegisterMessage(dynamicpb.NewMessageType(msgs.Get(i))); err != nil {
			t.Fatal(err)
		}
	}

	return embedFixture{
		types:   types,
		vehicle: msgs.ByName("Vehicle"),
		base:    msgs.ByName("Base"),
		meta:    msgs.ByName("Meta"),
		extra:   msgs.ByName("Extra"),
	}
}

func setString(m protoreflect.Message, name string, value string) {
	m.Set(m.Descriptor().Fields().ByName(protoreflect.Name(name)), protoreflect.ValueOfString(value))
}

func mutableMessage(m protoreflect.Message, name string) protoreflect.Message {
	return m.Mutable(m.Descriptor().Fields().ByName(protoreflect.Name(name))).Message()
}

func getString(m protoreflect.Message, path ...string) string {
	for _, name := range path[:len(path)-1] {
		m = m.Get(m.Descriptor().Fields().ByName(protoreflect.Name(name))).Message()
	}
	return m.Get(m.Descriptor().Fields().ByName(protoreflect.Name(path[len(path)-1]))).String()
}

type pathValue struct {
	path []string
	want string
}

func assertPaths(t *testing.T, m protoreflect.Message, expected []pathValue) {
	t.Helper()

	for _, e := range expected {
		if got := getString(m, e.path...); got != e.want {
			t.Errorf("%v = %q, want %q", e.path, got, e.want)
		}
	}
}

func (f embedFixture) newVehicle() *dynamicpb.Message {
	vehicle := dynamicpb.NewMessage(f.vehicle)
	setString(vehicle, "id", "bk_1")
	setString(vehicle, "name", "vehicle name")

	base := mutableMessage(vehicle, "entity_base")
	setString(base, "area_id", "ar_1")
	setString(base, "name", "base name")
	setString(base, "label", "base label")

	meta := mutableMessage(base, "meta")
	setString(meta, "created_at", "2026-12-17")
	setString(meta, "dup", "meta dup")

	extra := mutableMessage(vehicle, "extra")
	setString(extra, "dup", "extra dup")
	setString(extra, "label", "extra label")

	return vehicle
}

func assertJSON(t *testing.T, got []byte, want map[string]any) {
	t.Helper()

	var gotMap map[string]any
	if err := json.Unmarshal(got, &gotMap); err != nil {
		t.Fatalf("invalid JSON %s: %v", got, err)
	}
	gotNorm, _ := json.Marshal(gotMap)
	wantNorm, _ := json.Marshal(want)
	if string(gotNorm) != string(wantNorm) {
		t.Errorf("got  %s\nwant %s", gotNorm, wantNorm)
	}
}

func TestMarshalFlattensEmbedFields(t *testing.T) {
	f := newEmbedFixture(t)

	got, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(f.newVehicle())
	if err != nil {
		t.Fatal(err)
	}

	// name is shadowed by the outer field, label is declared by two embeds at the same
	// depth and dropped, dup resolves to the shallower extra.dup.
	assertJSON(t, got, map[string]any{
		"id":         "bk_1",
		"name":       "vehicle name",
		"area_id":    "ar_1",
		"created_at": "2026-12-17",
		"dup":        "extra dup",
	})
}

func TestMarshalFlattensEmbedFieldsWithJSONNames(t *testing.T) {
	f := newEmbedFixture(t)

	got, err := protojson.Marshal(f.newVehicle())
	if err != nil {
		t.Fatal(err)
	}

	assertJSON(t, got, map[string]any{
		"id":        "bk_1",
		"name":      "vehicle name",
		"areaId":    "ar_1",
		"createdAt": "2026-12-17",
		"dup":       "extra dup",
	})
}

func TestMarshalEmitDefaultValuesWithEmbedFields(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	setString(mutableMessage(vehicle, "entity_base"), "area_id", "ar_1")

	got, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(vehicle)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, map[string]any{"area_id": "ar_1"})

	got, err = protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}.Marshal(vehicle)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, map[string]any{
		"id":      "",
		"name":    "",
		"area_id": "ar_1",
	})
}

func TestMarshalSkipsUnsetEmbedFields(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	setString(vehicle, "id", "bk_1")

	for _, opts := range []protojson.MarshalOptions{
		{UseProtoNames: true},
		{UseProtoNames: true, EmitDefaultValues: true},
		{UseProtoNames: true, EmitUnpopulated: true},
	} {
		got, err := opts.Marshal(vehicle)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"id": "bk_1"}
		if opts.EmitDefaultValues || opts.EmitUnpopulated {
			want["name"] = ""
		}
		assertJSON(t, got, want)
	}
}

func TestMarshalFlattensEmbedFieldsInsideAny(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	setString(vehicle, "id", "bk_1")
	setString(mutableMessage(vehicle, "entity_base"), "area_id", "ar_1")

	anyMsg, err := anypb.New(vehicle)
	if err != nil {
		t.Fatal(err)
	}

	got, err := protojson.MarshalOptions{UseProtoNames: true, Resolver: f.types}.Marshal(anyMsg)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, got, map[string]any{
		"@type":   "type.googleapis.com/embedtest.Vehicle",
		"id":      "bk_1",
		"area_id": "ar_1",
	})
}

func TestUnmarshalPromotedFields(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	err := protojson.Unmarshal([]byte(`{"id":"bk_1","name":"vehicle name","area_id":"ar_1","createdAt":"2026-12-17","dup":"extra dup"}`), vehicle)
	if err != nil {
		t.Fatal(err)
	}

	assertPaths(t, vehicle, []pathValue{
		{[]string{"id"}, "bk_1"},
		{[]string{"name"}, "vehicle name"},
		{[]string{"entity_base", "area_id"}, "ar_1"},
		{[]string{"entity_base", "name"}, ""},
		{[]string{"entity_base", "meta", "created_at"}, "2026-12-17"},
		{[]string{"entity_base", "meta", "dup"}, ""},
		{[]string{"extra", "dup"}, "extra dup"},
	})
}

func TestUnmarshalAmbiguousPromotedFieldIsUnknown(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	if err := protojson.Unmarshal([]byte(`{"label":"x"}`), vehicle); err == nil {
		t.Fatal("expected an unknown field error")
	}
}

func TestUnmarshalNestedEmbedFields(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	err := protojson.Unmarshal([]byte(`{"area_id":"ar_1","entity_base":{"name":"base name","meta":{"dup":"meta dup"}}}`), vehicle)
	if err != nil {
		t.Fatal(err)
	}

	assertPaths(t, vehicle, []pathValue{
		{[]string{"entity_base", "area_id"}, "ar_1"},
		{[]string{"entity_base", "name"}, "base name"},
		{[]string{"entity_base", "meta", "dup"}, "meta dup"},
	})
}

func TestEmbedFieldsRoundTrip(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := f.newVehicle()
	// Shadowed and ambiguous fields are not representable in the flattened JSON.
	setString(mutableMessage(vehicle, "entity_base"), "name", "")
	setString(mutableMessage(vehicle, "entity_base"), "label", "")
	setString(mutableMessage(mutableMessage(vehicle, "entity_base"), "meta"), "dup", "")
	setString(mutableMessage(vehicle, "extra"), "label", "")

	for _, opts := range []protojson.MarshalOptions{{}, {UseProtoNames: true}, {EmitDefaultValues: true}} {
		b, err := opts.Marshal(vehicle)
		if err != nil {
			t.Fatal(err)
		}
		got := dynamicpb.NewMessage(f.vehicle)
		if err := protojson.Unmarshal(b, got); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(got, vehicle) {
			t.Errorf("round trip of %s: got %v, want %v", b, got, vehicle)
		}
	}
}

func TestUnmarshalDuplicatePromotedField(t *testing.T) {
	f := newEmbedFixture(t)

	vehicle := dynamicpb.NewMessage(f.vehicle)
	err := protojson.Unmarshal([]byte(`{"area_id":"ar_1","areaId":"ar_2"}`), vehicle)
	if err == nil {
		t.Fatal("expected a duplicate field error")
	}
}
