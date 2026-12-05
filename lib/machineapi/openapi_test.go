package machineapi_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/garamsh/naru/lib/machineapi"
)

type node = map[string]any

// requests are the schemas a request body holds. Their required properties are those a server
// refuses a body without, so a subset of the fields Go always writes; every other schema's are all
// of them.
var requests = []string{
	"Spec", "Volume", "File", "Service", "NetworkPolicy", "Rule", "PortRange", "Shape", "GPU",
	"SnapshotSource", "StopRequest", "ExecRequest", "SnapshotRequest", "AliasRequest",
	"RegisterRequest", "RenewRequest",
}

func description(t *testing.T) node {
	t.Helper()
	b, err := os.ReadFile("openapi.yaml")
	require.NoError(t, err)
	var d node
	require.NoError(t, yaml.Unmarshal(b, &d))
	return d
}

// at returns the value at keys under n, or nil.
func at(n any, keys ...string) any {
	for _, k := range keys {
		m, _ := n.(node)
		n = m[k]
	}
	return n
}

// wireTypes reads the package's source: the structs with JSON fields, and the string types with the
// values of their constants.
func wireTypes(t *testing.T) (structs map[string]*ast.StructType, enums map[string][]string) {
	t.Helper()
	structs, enums = map[string]*ast.StructType{}, map[string][]string{}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeSpec:
				if s, ok := n.Type.(*ast.StructType); ok && slices.ContainsFunc(s.Fields.List, func(f *ast.Field) bool { return jsonTag(f) != "" }) {
					structs[n.Name.Name] = s
				}
			case *ast.ValueSpec:
				if id, ok := n.Type.(*ast.Ident); ok && len(n.Values) == 1 {
					if lit, ok := n.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v, err := strconv.Unquote(lit.Value)
						require.NoError(t, err)
						enums[id.Name] = append(enums[id.Name], v)
					}
				}
			}
			return true
		})
	}
	return structs, enums
}

func jsonTag(f *ast.Field) string {
	if f.Tag == nil {
		return ""
	}
	raw, _ := strconv.Unquote(f.Tag.Value)
	return reflect.StructTag(raw).Get("json")
}

// schemaOf is the schema a field of the Go type e has, descriptions and bounds aside.
func schemaOf(t *testing.T, e ast.Expr) node {
	t.Helper()
	switch e := e.(type) {
	case *ast.StarExpr:
		return schemaOf(t, e.X)
	case *ast.ArrayType:
		if id, ok := e.Elt.(*ast.Ident); ok && id.Name == "byte" {
			return node{"type": "string", "format": "byte"}
		}
		return node{"type": "array", "items": schemaOf(t, e.Elt)}
	case *ast.MapType:
		return node{"type": "object", "additionalProperties": schemaOf(t, e.Value)}
	case *ast.SelectorExpr:
		require.Equal(t, "Time", e.Sel.Name, "a type of another package the test does not know")
		return node{"type": "string", "format": "date-time"}
	case *ast.Ident:
		switch e.Name {
		case "string":
			return node{"type": "string"}
		case "bool":
			return node{"type": "boolean"}
		case "uint16", "uint32":
			return node{"type": "integer", "minimum": 0}
		case "uint64":
			return node{"type": "integer", "format": "int64", "minimum": 0}
		case "int32":
			return node{"type": "integer", "format": "int32"}
		}
		require.True(t, ast.IsExported(e.Name), "the Go type %s the test does not know", e.Name)
		return node{"$ref": "#/components/schemas/" + e.Name}
	}
	require.FailNow(t, "a Go type the test does not know")
	return nil
}

// shape is s without what the Go types do not state.
func shape(s any) any {
	m, ok := s.(node)
	if !ok {
		return s
	}
	out := node{}
	for k, v := range m {
		if k != "description" && k != "maximum" {
			out[k] = shape(v)
		}
	}
	return out
}

func TestOpenAPI_DescribesTheGoTypes(t *testing.T) {
	d := description(t)
	assert.Equal(t, machineapi.Version, at(d, "info", "version"))
	assert.EqualValues(t, machineapi.SpecRelease, at(d, "info", "x-spec-release"))

	structs, enums := wireTypes(t)
	require.NotEmpty(t, structs, "no wire type found")
	require.NotEmpty(t, enums, "no enum found")
	schemas, ok := at(d, "components", "schemas").(node)
	require.True(t, ok)
	var want, got []string
	for name := range structs {
		want = append(want, name)
	}
	for name := range enums {
		want = append(want, name)
	}
	for name := range schemas {
		got = append(got, name)
	}
	require.ElementsMatch(t, want, got, "a schema for each wire type and enum, and no other")

	for name, values := range enums {
		var listed []string
		for _, v := range at(schemas, name, "enum").([]any) {
			listed = append(listed, v.(string))
		}
		assert.ElementsMatch(t, values, listed, "the values of %s", name)
		assert.Equal(t, "string", at(schemas, name, "type"), name)
	}
	for name, s := range structs {
		fields, always := node{}, []string{}
		for _, f := range s.Fields.List {
			field, opts, _ := strings.Cut(jsonTag(f), ",")
			require.NotEmpty(t, field, "%s has a field without a JSON name", name)
			fields[field] = schemaOf(t, f.Type)
			if opts != "omitempty" {
				always = append(always, field)
			}
		}
		assert.Equal(t, "object", at(schemas, name, "type"), name)
		assert.Equal(t, fields, shape(at(schemas, name, "properties")), "the properties of %s", name)
		var required []string
		list, _ := at(schemas, name, "required").([]any)
		for _, v := range list {
			required = append(required, v.(string))
		}
		if slices.Contains(requests, name) {
			assert.Subset(t, always, required, "the required properties of %s", name)
		} else {
			assert.ElementsMatch(t, always, required, "the required properties of %s", name)
		}
	}
}

// operation is a request of the client, by its method's name: the schemas of its JSON bodies, or
// "bytes".
type operation struct {
	call            func(context.Context, *machineapi.Client) error
	request, answer string
}

func TestOpenAPI_DescribesTheClientsOperations(t *testing.T) {
	d := description(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	cert := &x509.Certificate{Raw: []byte("cert"), PublicKey: &key.PublicKey}
	// The names in capitals are the path parameters.
	const n, h = "NAME", "HOSTNAME"
	ops := map[string]operation{
		"Info": {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Info(ctx); return err }, "", "Info"},
		"CreateMachine": {func(ctx context.Context, c *machineapi.Client) error {
			_, _, err := c.CreateMachine(ctx, n, machineapi.Spec{})
			return err
		}, "Spec", "Machine"},
		"Machine":      {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Machine(ctx, n); return err }, "", "Machine"},
		"Machines":     {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Machines(ctx); return err }, "", "MachineList"},
		"StartMachine": {func(ctx context.Context, c *machineapi.Client) error { _, err := c.StartMachine(ctx, n); return err }, "", "Machine"},
		"StopMachine": {func(ctx context.Context, c *machineapi.Client) error {
			_, err := c.StopMachine(ctx, n, machineapi.StopRequest{})
			return err
		}, "StopRequest", "Machine"},
		"DeleteMachine": {func(ctx context.Context, c *machineapi.Client) error { return c.DeleteMachine(ctx, n) }, "", "Machine"},
		"PutSnapshot": {func(ctx context.Context, c *machineapi.Client) error {
			_, _, err := c.PutSnapshot(ctx, n, machineapi.SnapshotRequest{})
			return err
		}, "SnapshotRequest", "Snapshot"},
		"Snapshot":       {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Snapshot(ctx, n); return err }, "", "Snapshot"},
		"Snapshots":      {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Snapshots(ctx); return err }, "", "SnapshotList"},
		"DeleteSnapshot": {func(ctx context.Context, c *machineapi.Client) error { return c.DeleteSnapshot(ctx, n) }, "", ""},
		"Exec": {func(ctx context.Context, c *machineapi.Client) error {
			_, err := c.Exec(ctx, n, machineapi.ExecRequest{})
			return err
		}, "ExecRequest", "ExecResult"},
		"ReadFile":  {func(ctx context.Context, c *machineapi.Client) error { _, err := c.ReadFile(ctx, n, "/f"); return err }, "", "bytes"},
		"WriteFile": {func(ctx context.Context, c *machineapi.Client) error { return c.WriteFile(ctx, n, "/f", []byte("x")) }, "bytes", ""},
		"Events":    {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Events(ctx, "1"); return err }, "", "EventPage"},
		"PutAlias": {func(ctx context.Context, c *machineapi.Client) error {
			_, _, err := c.PutAlias(ctx, h, machineapi.AliasRequest{})
			return err
		}, "AliasRequest", "Alias"},
		"Alias":       {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Alias(ctx, h); return err }, "", "Alias"},
		"DeleteAlias": {func(ctx context.Context, c *machineapi.Client) error { return c.DeleteAlias(ctx, h) }, "", ""},
		"Register":    {func(ctx context.Context, c *machineapi.Client) error { _, err := c.Register(ctx, "t", nil); return err }, "RegisterRequest", "Credential"},
		"Renew": {func(ctx context.Context, c *machineapi.Client) error {
			_, err := c.Renew(ctx, key, cert, []byte("csr"))
			return err
		}, "RenewRequest", "Credential"},
	}
	var methods, listed []string
	for m := range reflect.TypeFor[*machineapi.Client]().Methods() {
		methods = append(methods, m.Name)
	}
	for name := range ops {
		listed = append(listed, name)
	}
	require.NotEmpty(t, methods)
	require.ElementsMatch(t, methods, listed, "every method of the client is an operation here")

	var request, contentType string
	var query []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(machineapi.PathPrefix, "/"))
		path = strings.NewReplacer(h, "{hostname}", n, "{name}").Replace(path)
		request, contentType = strings.ToLower(r.Method)+" "+path, r.Header.Get("Content-Type")
		for q := range r.URL.Query() {
			query = append(query, q)
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	client, err := machineapi.New(srv.URL, srv.Client())
	require.NoError(t, err)

	body := func(content any) string {
		if at(content, "application/octet-stream") != nil {
			return "bytes"
		}
		ref, _ := at(content, "application/json", "schema", "$ref").(string)
		return strings.TrimPrefix(ref, "#/components/schemas/")
	}
	paths, ok := at(d, "paths").(node)
	require.True(t, ok)
	var described, called []string
	for path, item := range paths {
		for method := range item.(node) {
			if method != "parameters" {
				described = append(described, method+" "+path)
			}
		}
	}
	for name, op := range ops {
		query = nil
		require.NoError(t, op.call(t.Context(), client), name)
		called = append(called, request)
		method, path, _ := strings.Cut(request, " ")
		o := at(paths, path, method)
		if !assert.NotNil(t, o, "%s: openapi.yaml has no %s", name, request) {
			continue
		}
		assert.Equal(t, op.request, body(at(o, "requestBody", "content")), "%s: the request body", name)
		assert.Equal(t, contentType == "application/octet-stream", op.request == "bytes", "%s: the content type %q", name, contentType)
		var successes int
		for status, response := range at(o, "responses").(node) {
			if status != "default" {
				successes++
				assert.Equal(t, op.answer, body(at(response, "content")), "%s: the answer of %s", name, status)
			}
		}
		assert.NotZero(t, successes, "%s: no success status", name)
		var params []string
		for _, level := range []any{at(paths, path, "parameters"), at(o, "parameters")} {
			list, _ := level.([]any)
			for _, p := range list {
				if at(p, "in") == "query" {
					params = append(params, at(p, "name").(string))
				}
			}
		}
		assert.ElementsMatch(t, query, params, "%s: the query parameters", name)
	}
	assert.ElementsMatch(t, called, described, "openapi.yaml has the client's operations and no other")
}
