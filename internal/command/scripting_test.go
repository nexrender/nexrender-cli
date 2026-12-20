package command

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nexrender/nexrender-cli/internal/clierr"
)

func TestScriptingCapabilitiesAndReceipts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected method or missing token")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.RequestURI() {
		case "/api/v2/scripting/capabilities?backend=lottie":
			io.WriteString(w, `{"version":1,"backend":"lottie","enabled":true,"capabilities":["text.set"]}`)
		case "/api/v2/scripting/capabilities?backend=ae":
			io.WriteString(w, `{"version":1,"backend":"ae","enabled":false,"capabilities":[]}`)
		case "/api/v2/jobs/example":
			io.WriteString(w, `{"id":"example","status":"finished","scripting":{"attempts":[{"mode":"isolated","profile":"nx/1","backend":"lottie","route":"actions","status":"finished","logs":["updated"],"warnings":[{"code":"FEATURE_SKIPPED"}]}]}}`)
		case "/api/v2/jobs/denied":
			io.WriteString(w, `{"id":"denied","status":"error","stats":{"error":"LOTTIE_EMBEDDED_EXPRESSION"}}`)
		case "/api/v2/jobs/denied/logs":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/jobs/clean":
			io.WriteString(w, `{"id":"clean","status":"finished"}`)
		case "/api/v2/jobs/inspected":
			io.WriteString(w, `{"id":"inspected","status":"finished","scripting":{"attempts":[{"mode":"isolated","profile":"nx/1","backend":"lottie","route":"actions","status":"finished","operations":0,"logs":[],"warnings":[]}]}}`)
		case "/api/v2/jobs/sampled":
			io.WriteString(w, `{"id":"sampled","status":"finished","scripting":{"attempts":[{"mode":"isolated","profile":"nx/1","backend":"lottie","route":"lottie-fallback","status":"finished","operations":5,"logs":[],"warnings":[]}]}}`)
		case "/api/v3/templates/denied":
			io.WriteString(w, `{"id":"denied","displayName":"Badge","type":"json","engine":"lottie","status":"error","error":"LOTTIE_EMBEDDED_EXPRESSION","createdAt":"2026-08-28T00:00:00Z","updatedAt":"2026-08-28T00:00:01Z"}`)
		default:
			t.Errorf("unexpected URL %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		args []string
		want string
		code int
	}{
		{[]string{"scripting", "capabilities", "--backend", "lottie", "--jq", ".data.capabilities[0]"}, "text.set", 0},
		{[]string{"scripting", "capabilities", "--backend", "ae", "--jq", ".data.enabled"}, "false", 0},
		{[]string{"scripting", "capabilities", "--backend", "bad"}, "choose --backend", clierr.ExitUsage},
		{[]string{"job", "show", "example", "--jq", ".data.scripting.attempts[0].warnings[0].code"}, "FEATURE_SKIPPED", 0},
		{[]string{"job", "wait", "denied", "--jq", ".data.stats.error"}, "LOTTIE_EMBEDDED_EXPRESSION", 0},
		{[]string{"job", "diagnose", "denied", "--jq", ".data.findings[0].hint"}, "scripting capabilities --backend lottie", 0},
		{[]string{"job", "show", "clean", "--jq", ".data.scripting == null"}, "true", 0},
		{[]string{"job", "show", "inspected", "--jq", ".data.scripting.attempts[0].operations == 0"}, "true", 0},
		{[]string{"job", "show", "sampled", "--jq", ".data.scripting.attempts[0].route"}, "lottie-fallback", 0},
		{[]string{"template", "wait", "denied"}, "scripting capabilities --backend lottie", clierr.ExitConflict},
	} {
		state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(""))
		if code := Execute(context.Background(), state, append([]string{"--json"}, tc.args...)); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v exit %d: %s %s", tc.args, code, out, stderr)
		}
	}
}

func TestScriptRoundTrip(t *testing.T) {
	const remote = `{"type":"script","src":"https://assets.example.test/p.js","digest":"8bc75fd58ee37ea7951ba8542035e84403d112b8898e6f723ae8dcd2b42834d3","parameters":[{"key":"label","value":"café"},{"type":"array","key":"values","value":[false,null,0,""]},{"key":"hero","value":"https://assets.example.test/hero.png"}]}`
	const stored = `{"template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","composition":"Main"},"assets":[{"type":"text","layerName":"Title","value":"First"},` + remote + `]}`
	const linked = `{"template":{"src":"https://assets.example.test/p.json"},"settings":{"engine":"lottie","type":"video"},"assets":[{"type":"script","src":"data:text/javascript;base64,bngubG9nKCJ0ZXN0Iik="}]}`
	const archive = `{"template":{"src":"https://assets.example.test/p.lottie","composition":"Badge"},"settings":{"engine":"lottie","type":"video"},"assets":[{"type":"script","src":"data:text/javascript,nx.transform.position.set(nx.project.root.layer('Badge'), [8, 0])"}]}`
	const automatic = `{"template":{"src":"https://assets.example.com/badge.json"},"settings":{"engine":"lottie","type":"video","quality":"draft"}}`
	const selected = `{"template":{"src":"https://assets.example.test/p.lottie","composition":"Main"},"settings":{"engine":"lottie","type":"video"},"assets":[{"type":"text","layerName":"Title","value":"First"}]}`
	const template = `{"template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAV","composition":"Main"},"settings":{"type":"video","quality":"draft"}}`
	const legacy = `{"template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","composition":"Main"},"assets":[{"type":"script","src":"data:text/javascript,nexrender.log(NX.get('k'))","parameters":[{"key":"k","value":false}]},{"type":"script","src":"https://assets.example.test/legacy.jsx","keyword":"MY","sandbox":true}]}`
	const child = `"type":"job","template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","composition":"Main"},"assets":[` + remote + `]`
	for _, tc := range []struct{ name, command, action, endpoint, body string }{
		{"stored", "job", "submit", "jobs", stored},
		{"linked", "job", "submit", "jobs", linked},
		{"selected-animation", "job", "submit", "jobs", archive},
		{"embedded-only", "job", "submit", "jobs", automatic},
		{"embedded-with-text", "job", "submit", "jobs", selected},
		{"embedded-stored", "job", "submit", "jobs", template},
		{"compatibility", "job", "submit", "jobs", legacy},
		{"nested", "job", "submit", "jobs", `{"template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","composition":"Parent"},"assets":[{"layerName":"Child",` + child + `}]}`},
		{"join", "job", "join", "jobs/join", `{"assets":[{` + child + `},{"type":"video","src":"https://assets.example.test/video.mp4"}]}`},
		{"batch", "batch", "submit", "batches", `{"jobs":[` + linked + "," + stored + "," + legacy + `]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expected any
			if err := json.Unmarshal([]byte(tc.body), &expected); err != nil {
				t.Fatal(err)
			}
			sent := make(chan any, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v2/"+tc.endpoint {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				var received any
				if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
					t.Error(err)
				}
				sent <- received
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				io.WriteString(w, `{"id":"created","batchId":"batch","status":"queued"}`)
			}))
			defer server.Close()
			for _, dryRun := range []bool{true, false} {
				args := []string{"--json", tc.command, tc.action}
				if dryRun {
					args = append(args, "--dry-run")
				}
				state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(tc.body))
				if code := Execute(context.Background(), state, args); code != 0 {
					t.Fatalf("exit %d: %s %s", code, out, stderr)
				}
				var got any
				if dryRun {
					if len(sent) != 0 {
						t.Fatal("dry run sent a request")
					}
					var envelope struct{ Data any }
					if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
						t.Fatal(err)
					}
					got = envelope.Data
				} else {
					select {
					case got = <-sent:
					default:
						t.Fatal("submission missing")
					}
				}
				if !reflect.DeepEqual(expected, got) {
					t.Fatalf("dry run %v changed payload\nwant %v\ngot %v", dryRun, expected, got)
				}
			}
		})
	}
}

func TestScriptingCheckDoesNotRunOrEchoSource(t *testing.T) {
	state, out, _ := testState(t, "invalid", strings.NewReader(`throw new Error('confidential'); nx.text.set(nx.project.root.layer('Title'), 'x'); new File('private');`))
	state.Credential = nil // local preflight must not resolve credentials
	if code := Execute(context.Background(), state, []string{"scripting", "check", "--json"}); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var envelope struct{ Data scriptReport }
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	r := envelope.Data
	if strings.Contains(out.String(), "confidential") || strings.Contains(out.String(), "private") || !slices.Equal(r.Globals, []string{"nx"}) || len(r.Findings) != 1 || !slices.Equal(r.Capabilities, []string{"comp.layers", "project.root", "text.set"}) {
		t.Fatalf("unsafe or inaccurate report %s", out)
	}
	if digest := inspectScript([]byte(`nx.log("test")`)).Digest; digest != "8bc75fd58ee37ea7951ba8542035e84403d112b8898e6f723ae8dcd2b42834d3" {
		t.Fatal(digest)
	}
	migration := inspectScript([]byte(`nexrender.log(NX.get("f", [])); $.evalFile("helpers.js"); app.project.importFile(new ImportOptions());`))
	if len(migration.Findings) != 4 || !slices.Contains(migration.Capabilities, "log") {
		t.Fatal(migration)
	}
}

func TestScriptCheckUnderstandsSharedParametersAndResourceCalls(t *testing.T) {
	r := inspectScript([]byte(`const image = nx.assets.image(nx.assets.json(NX.get("url")).hero); nx.image.replace(nx.project.root.layer("photo"), image)`))
	if len(r.Findings) != 0 || !slices.Equal(r.Capabilities, []string{"assets.image", "assets.json", "comp.layers", "image.replace", "project.root"}) {
		t.Fatal(r)
	}
	expr := inspectScript([]byte(`layer.opacity.expression = "linear(time,0,1,0,value)"`))
	if !slices.Contains(expr.Capabilities, "expressions.ae") {
		t.Fatal(expr)
	}
	keys := inspectScript([]byte(`layer.opacity.setValuesAtTimes([0, 1], [0, 100])`))
	if !slices.Equal(keys.Capabilities, []string{"ae.key"}) {
		t.Fatal(keys)
	}
	mixed := inspectScript([]byte(`nexrender.log("Hello"); nx.log("World")`))
	if len(mixed.Findings) != 1 || !strings.Contains(mixed.Findings[0], "separate scripts") {
		t.Fatal(mixed)
	}
}

func TestScriptCheckMediaLayers(t *testing.T) {
	for _, kind := range []string{"Image", "Video", "Audio"} {
		asset := strings.ToLower(kind)
		input := `nx.layer.add` + kind + `(nx.project.root, {name:"Intro", source:nx.assets.` + asset + `(nx.params.get("url"))})`
		r := inspectScript([]byte(input))
		want := []string{"assets." + asset, "layer.add" + kind, "project.root"}
		if !slices.Equal(r.Capabilities, want) || len(r.Findings) != 0 {
			t.Errorf("%s: got %+v, want %v", kind, r, want)
		}
	}
	if r := inspectScript([]byte(`nx.layer.addImageSequence(comp, options); nx.layer.addAudioFile(comp, options)`)); len(r.Capabilities) != 0 {
		t.Fatal("reported unsupported media methods", r)
	}
}

func TestScriptCheckRecognizesSourceTextKeys(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`layer.sourceText.keyValue(2).text`, []string{"keys.text.list"}},
		{`layer.property("Source Text").valueAtTime(0.5, true)`, []string{"keys.text.valueAt"}},
		{`var p=layer("ADBE Text Document"); p.setValueAtKey(1,"Open"); p.valueAtTime(0,true)`,
			[]string{"keys.text.list", "keys.text.replace", "keys.text.valueAt"}},
		{`layer.sourceText.setValuesAtTimes([0,1],["A","B"]); layer.opacity.removeKey(1)`,
			[]string{"ae.key", "keys.text.list", "keys.text.replace"}},
	} {
		if r := inspectScript([]byte(tc.source)); !slices.Equal(r.Capabilities, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.source, r.Capabilities, tc.want)
		}
	}
}

func TestScriptCheckRecognizesNumericTracks(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`nx.property.list(layer)`, []string{"property.list"}},
		{`nx.property.keys.valueAt(layer, "shape.2.strokeWidth", 6.5)`, []string{"property.valueAt"}},
		{`layer.cameraOption("ADBE Camera Zoom").keyValue(1)`, []string{"property.keys.list"}},
		{`layer.effect(1)(1).setInterpolationTypeAtKey(1, KeyframeInterpolationType.LINEAR)`,
			[]string{"property.keys.list", "property.keys.replace"}},
		{`var box=layer.content(1)("ADBE Vector Rect Size"); box.setValueAtTime(2 * comp.frameDuration,[80,90]); box.valueAtTime(0,true)`,
			[]string{"property.keys.list", "property.keys.replace", "property.valueAt"}},
	} {
		if r := inspectScript([]byte(tc.source)); !slices.Equal(r.Capabilities, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.source, r.Capabilities, tc.want)
		}
	}
}

func TestScriptCheckLegacyIdentifiers(t *testing.T) {
	for _, source := range []string{
		`NX.call("discount",[4])`, `nexrender.replaceFootage(layer,"photo.png")`, `nexrender.evaluate(layer,"time")`,
		`app.project.renderQueue.items`, `app.project.save()`,
		`$.writeln("debug")`, `#target aftereffects`, `#targetengine "main"`, `app.executeCommand(1)`,
		`child.parent = offset`,
	} {
		if r := inspectScript([]byte(source)); len(r.Findings) == 0 || (len(r.Findings) == 1 && strings.Contains(r.Findings[0], "compatibility helpers")) {
			t.Errorf("missing migration hint for %s", source)
		}
	}
}

func TestScriptCheckShapeHierarchyAndText(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`nx.layer.setParent(nx.layer.addShape(comp, options), parent)`, []string{"layer.addShape", "layer.setParent"}},
		{`nx.layer.setParent(child, null); nx.layer.parent(child) === null`, []string{"layer.info", "layer.setParent"}},
		{`child.setParentWithJump(offset); child.setParentWithJump()`, []string{"layer.setParent"}},
		{`nx.text.info(title).boxTextSize`, []string{"text.info"}},
		{`var doc = title.sourceText.value; doc.boxOverflow; doc.composedLineCount`, []string{"text.info"}},
	} {
		r := inspectScript([]byte(tc.source))
		if !slices.Equal(r.Capabilities, tc.want) || len(r.Findings) != 0 {
			t.Errorf("%s: got %+v, want %v", tc.source, r, tc.want)
		}
	}
}

func TestScriptCheckCompositing(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`nx.layer.blendingMode.set(badge, "softLight")`, []string{"layer.blendingMode.set"}},
		{`nx.layer.blendingMode.get(badge)`, []string{"layer.blendingMode.get"}},
		{`badge.blendingMode = BlendingMode.SCREEN`, []string{"layer.blendingMode.set"}},
		{`badge.blendingMode === BlendingMode.HARD_LIGHT`, []string{"layer.blendingMode.get"}},
		{`var old = badge.blendingMode; badge.blendingMode=old`, []string{"layer.blendingMode.get", "layer.blendingMode.set"}},
		{`badge.motionBlur = true`, []string{"layer.motionBlur.set"}},
		{`badge.enabled = !badge.shy && badge.solo; badge.audioEnabled = false`, []string{"layer.audioEnabled.set", "layer.enabled.set", "layer.shy.get", "layer.solo.get"}},
		{`nx.solid.color.set(badge,nx.solid.color.get(bg))`, []string{"solid.color.get", "solid.color.set"}},
	} {
		r := inspectScript([]byte(tc.source))
		if !slices.Equal(r.Capabilities, tc.want) || len(r.Findings) != 0 {
			t.Errorf("%s: got %+v, want %v", tc.source, r, tc.want)
		}
	}
	r := inspectScript([]byte(`solid.source.mainSource.color = [0, 0, 1]`))
	if len(r.Capabilities) != 0 || len(r.Findings) != 1 || !strings.Contains(r.Findings[0], "nx.solid.color") {
		t.Fatal(r)
	}
}

func TestScriptCheckRecognizesPortableOperations(t *testing.T) {
	operations := []string{
		"audio.levels.set", "comp.info", "comp.time.get", "comp.time.set", "effect.get", "keys.anchor.valueAt", "keys.opacity.list", "keys.position.replace",
		"keys.text.list", "keys.text.replace", "keys.text.valueAt",
		"layer.activeAt", "layer.addAudio", "layer.addImage", "layer.addNull", "layer.addShape", "layer.addSolid", "layer.addText", "layer.addVideo",
		"layer.audioEnabled.get", "layer.blendingMode.get", "layer.blendingMode.set", "layer.duplicate", "layer.fromComp", "layer.info",
		"layer.markers.replace", "layer.motionBlur.set", "layer.move", "layer.remove", "layer.rename", "layer.setParent", "layer.solo.get",
		"layer.source", "layer.sourceRectAt", "layer.toComp", "markers.list", "mask.opacity.get", "property.get", "property.info",
		"property.keys.list", "property.keys.replace", "property.list", "property.set", "property.valueAt",
		"shape.fill.set", "shape.path.get", "solid.color.get", "solid.color.set", "text.info", "text.style.set", "time.range.get",
		"transform.orientation.get", "transform.yRotation.set",
	}
	code := "nx." + strings.Join(operations, "(); nx.") + "(); nx.keys.secret.list(); nx.shape.secret.get(); nx.property.unlisted()"
	r := inspectScript([]byte(code))
	if !slices.Equal(r.Capabilities, operations) || len(r.Findings) != 0 {
		t.Fatal(r)
	}
}

func TestScriptCheckRecognizesSceneHelpers(t *testing.T) {
	traversal := inspectScript([]byte(`nx.project.compositions(); nx.project.composition("Card"); nx.layer.parent(child)`))
	if !slices.Equal(traversal.Capabilities, []string{"comp.layers", "layer.info", "layer.source", "project.root"}) {
		t.Fatal(traversal)
	}
	script := `var comp = app.project.item(1), title = comp.layer("Title")
	comp.time = comp.workAreaStart
	if (title.activeAtTime(comp.time) && !title.parent) {
		var bounds = title.sourceRectAtTime(comp.time, false)
		title.compPointToSource(title.sourcePointToComp([bounds.left, bounds.top]))
	}`
	expected := []string{"comp.info", "comp.layers", "comp.time.get", "comp.time.set", "layer.activeAt", "layer.fromComp",
		"layer.info", "layer.sourceRectAt", "layer.toComp", "project.items"}
	if report := inspectScript([]byte(script)); !slices.Equal(report.Capabilities, expected) {
		t.Fatal(report)
	}
}

func TestScriptCheckRecognizesRenderingMetadata(t *testing.T) {
	for _, tc := range []struct {
		fields string
		want   []string
	}{
		{"dropFrame draft3d hideShyLayers preserveNestedFrameRate preserveNestedResolution resolutionFactor motionBlurAdaptiveSampleLimit motionBlurSamplesPerFrame shutterAngle shutterPhase", []string{"comp.info"}},
		{"motionBlur", []string{"comp.info", "layer.motionBlur.get"}},
		{"stretch isNameSet isNameFromSource canSetCollapseTransformation canSetTimeRemapEnabled collapseTransformation preserveTransparency threeDPerChar", []string{"layer.info"}},
		{"frameBlending", []string{"comp.info", "layer.info"}},
		{"motionBlurUnknown stretchFactor", nil},
	} {
		for _, field := range strings.Fields(tc.fields) {
			got := inspectScript([]byte("var item = app.project.activeItem; item." + field))
			if !slices.Equal(got.Capabilities, tc.want) {
				t.Errorf("%s: got %v, want %v", field, got.Capabilities, tc.want)
			}
		}
	}
	got := inspectScript([]byte("nx.comp.info(comp).motionBlur; nx.layer.info(layer).stretch"))
	if !slices.Equal(got.Capabilities, []string{"comp.info", "layer.info"}) || len(got.Findings) != 0 {
		t.Fatal(got)
	}
}

func TestScriptCheckRecognizesAELayerEdits(t *testing.T) {
	script := `var items = app.project.item(1).layers, copy = items[1].duplicate()
	copy.name = "Title copy"
	copy.moveAfter(items[1])
	copy.remove()
	items.addSolid([1, 0, 0], "Red", 80, 80, 1, 2)`
	expected := []string{"comp.layers", "layer.addSolid", "layer.duplicate", "layer.move", "layer.remove", "layer.rename", "project.items"}
	report := inspectScript([]byte(script))
	if !slices.Equal(report.Capabilities, expected) {
		t.Fatal(report)
	}
}

func TestScriptCheckRejectsInvalidInput(t *testing.T) {
	for _, source := range []string{"", "\x00", "\xff", strings.Repeat("x", 256*1024+1)} {
		state, out, _ := testState(t, "invalid", strings.NewReader(source))
		state.Credential = nil
		if code := Execute(context.Background(), state, []string{"scripting", "check", "--json"}); code != clierr.ExitValidation {
			t.Fatalf("got %d for %d bytes: %s", code, len(source), out)
		}
	}
}
