package command

import (
	"io"
	"net/http"
	"regexp"
	"slices"

	"github.com/nexrender/nexrender-cli/internal/api"
	"github.com/nexrender/nexrender-cli/internal/client"
	"github.com/nexrender/nexrender-cli/internal/clierr"
	"github.com/nexrender/nexrender-cli/internal/validate"
	"github.com/spf13/cobra"
)

func newScriptingCommand(state *State) *cobra.Command {
	cmd := &cobra.Command{Use: "scripting", Short: "Discover script support and check local JavaScript"}
	var backend string
	capabilities := &cobra.Command{
		Use: "capabilities", Short: "Show the team's available scripting operations for a renderer", Args: cobra.NoArgs,
		Long: "Check isolated scripting availability for a renderer. Embedded Lottie expressions require scripting access even without a script asset. Ordinary Lottie keyframes do not require scripting access. This check does not inspect a template.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if backend != "ae" && backend != "lottie" {
				return clierr.Usage("choose --backend ae or --backend lottie")
			}
			apiClient, _, err := state.API()
			if err != nil {
				return err
			}
			params := &api.GetScriptingCapabilitiesParams{Backend: api.GetScriptingCapabilitiesParamsBackend(backend)}
			response, err := apiClient.V2.GetScriptingCapabilitiesWithResponse(cmd.Context(), params)
			if err != nil {
				return client.NetworkError(err)
			}
			if response.StatusCode() != http.StatusOK || response.JSON200 == nil {
				return client.HTTPError(response.StatusCode(), response.Body, responseHeaders(response.HTTPResponse))
			}
			return state.Printer(state.Out).Success(response.JSON200, "Scripting support for "+backend,
				func(w io.Writer) error { return printJSON(w, response.JSON200) })
		},
	}
	capabilities.Flags().StringVar(&backend, "backend", "", "renderer to inspect (ae or lottie)")

	var file string
	check := &cobra.Command{
		Use: "check", Short: "Review source locally for migration and calculate its optional SHA-256 digest", Args: cobra.NoArgs,
		Long: "Scan a local JavaScript file or stdin. No request is made and no code runs. Matches are advisory and include comments and optional branches.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			source, err := readInput(state.In, file, validate.MaxScriptBytes)
			if err != nil {
				return err
			}
			if !validate.ValidSource(source) {
				return clierr.Validation("invalid script source", "Use non-empty UTF-8 JavaScript without NUL characters.")
			}
			report := inspectScript(source)
			return state.Printer(state.Out).Success(report, report.Note, func(w io.Writer) error { return printJSON(w, report) })
		},
	}
	check.Flags().StringVarP(&file, "file", "f", "-", "JavaScript source file or - for stdin")
	cmd.AddCommand(capabilities, check)
	return cmd
}

type scriptReport struct {
	Globals      []string `json:"likelyGlobals"`
	Digest       string   `json:"digest"`
	Capabilities []string `json:"likelyCapabilities"`
	Findings     []string `json:"findings"`
	Note         string   `json:"note"`
}

// Keep this allowlist limited to public operations. A report must never echo
// arbitrary identifiers from customer code, including property names.
var scriptOperations = regexp.MustCompile(`\bnx\.(` +
	`project\.root|comp\.(?:info|time\.(?:get|set))|` +
	`layer\.(?:info|source|activeAt|sourceRectAt|toComp|fromComp|rename|duplicate|move|remove|setParent|addSolid|addNull|addText|addImage|addVideo|addAudio|addShape)|` +
	`(?:layer\.)?markers\.(?:list|replace)|` +
	`keys\.(?:opacity|position|anchor|scale|rotation|text)\.(?:list|replace|valueAt)|` +
	`property\.(?:list|info|get|set|valueAt|keys\.(?:list|replace|valueAt))|` +
	`text\.info|(?:text(?:\.style)?|effect|time\.range|audio\.levels|mask\.(?:opacity|path)|` +
	`shape\.(?:fill|stroke|path)|solid\.color|layer\.(?:blendingMode|enabled|solo|shy|motionBlur|audioEnabled)|` +
	`transform\.(?:opacity|scale|position|anchor|rotation|orientation|[xyz]Rotation))\.(?:get|set)|` +
	`(?:video|audio|image)\.replace|assets\.(?:json|video|audio|image)|expressions\.set|` +
	`capabilities\.(?:list|supports|describe)|optional|log|warn|fail)\b`)

// This is a migration aid, never an authorization check. Only report known
// identifiers so pasted source, URLs, and parameter values stay local.
func inspectScript(source []byte) scriptReport {
	report := scriptReport{
		Globals: []string{}, Digest: validate.ScriptDigest(source),
		Capabilities: []string{}, Findings: []string{},
		Note: "Advisory text matches can include optional calls and miss dynamic use. The API and worker validate every script and target.",
	}
	for _, rule := range []struct{ pattern, advice string }{
		{`\b(File|Folder|nxWorkpath)\b`, "Read public HTTPS JSON with nx.assets.json and use nx.log for short diagnostics."},
		{`\b(importFile|ImportOptions|replaceSource|replaceFootage)\b`, "For images, use nx.layer.addImage or nx.image.replace with an image from nx.assets.image(url)."},
		{`\$\s*\.\s*evalFile\b|#include\b|\b(eval|Function|require|import)\s*\(`, "Bundle dependencies into one JavaScript file before submission."},
		{`#target(?:engine)?\b|\$\s*\.\s*(?:writeln|write|sleep|global|os|fileName|engineName)\b|\b(?:BridgeTalk|ScriptUI)\b`, "Remove ExtendScript host directives, UI and globals. Use nexrender.log or nx.log for diagnostics."},
		{`\bNX\s*\.\s*(?:call\s*\(|get\s*\([^)]*,)`, "Keep functions in your script and pass literal JSON parameters to them."},
		{`\bnexrender\s*\.\s*evaluate\s*\(`, "Use property.expression on eligible AE properties or nx.expressions.set in a separate portable script."},
		{`\bapp\s*\.\s*(?:open\b|quit\b|executeCommand\b|project\s*\.\s*(?:save|saveWithDialog|close|renderQueue)\b)`, "Leave application control, project files and render queue control to the job."},
		{`\b(Socket|system|ExternalObject|fetch|process)\b`, "Move network, system and plugin access outside the script."},
		{`\.\s*expression\s*=`, "Check the expression and target against isolated After Effects support. Use nx.expressions.set for portable edits."},
		{`\b(setValueAtKey|setValueAtTime|setValuesAtTimes|removeKey|setInterpolationTypeAtKey)\b`, "AE key edits support selected numeric properties, 2D transforms and held captions. Use frame * comp.frameDuration for whole-frame times."},
		{`\baddKey\s*\(`, "Use setValueAtTime on an eligible AE property. For portable scripts, check nx.keys or nx.property.keys before replacing a full track."},
		{`\.\s*parent\s*=[^=]`, "Direct parent assignment is unavailable. AE setParentWithJump and portable nx.layer.setParent preserve local transforms, so the child may move."},
		{`\.\s*mainSource\s*\.\s*color\b`, "Use nx.solid.color in a separate portable script. After Effects solids with a shared source are read-only."},
	} {
		if regexp.MustCompile(rule.pattern).Match(source) {
			report.Findings = append(report.Findings, rule.advice)
		}
	}
	for _, match := range regexp.MustCompile(`\b(nx|app|NX|nexrender)\s*\.`).FindAllSubmatch(source, -1) {
		report.Globals = append(report.Globals, string(match[1]))
	}
	slices.Sort(report.Globals)
	report.Globals = slices.Compact(report.Globals)
	if slices.Contains(report.Globals, "nx") {
		for _, match := range scriptOperations.FindAllSubmatch(source, -1) {
			op := string(match[1])
			switch op {
			case "expressions.set":
				op = "expressions.ae"
			case "property.keys.valueAt":
				op = "property.valueAt"
			case "optional":
				op = "capabilities.optional"
			}
			report.Capabilities = append(report.Capabilities, op)
		}
		if regexp.MustCompile(`\.(?:layer|layers|precomp)\s*\(`).Match(source) {
			report.Capabilities = append(report.Capabilities, "comp.layers")
		}
		if regexp.MustCompile(`\.precomp\s*\(`).Match(source) {
			report.Capabilities = append(report.Capabilities, "layer.source")
		}
		if regexp.MustCompile(`\bnx\.project\.compositions?\s*\(`).Match(source) {
			report.Capabilities = append(report.Capabilities, "project.root", "comp.layers", "layer.source")
		}
		if regexp.MustCompile(`\bnx\.layer\.parent\s*\(`).Match(source) {
			report.Capabilities = append(report.Capabilities, "layer.info")
		}
	}
	if slices.Contains(report.Globals, "app") || slices.Contains(report.Globals, "nexrender") {
		if slices.Contains(report.Globals, "nx") {
			report.Findings = append(report.Findings, "Use separate scripts for the nx and After Effects APIs. Both can read NX.get(key).")
		} else {
			report.Findings = append(report.Findings, "AE compatibility helpers are specific to After Effects. Use nx for scripts shared with Lottie.")
		}
		for op, pattern := range map[string]string{
			"log":           `\b(?:nexrender\.log|alert|prompt|confirm)\s*\(`,
			"project.items": `\bapp\.project\.(?:items?|numItems)\b`,
			"comp.layers":   `\b(?:selectLayersBy\w+|layers?|numLayers)\b`,
			// frameBlending exists on both AE objects. This local scan cannot resolve aliases.
			"comp.info": `\.(?:displayStartFrame|displayStartTime|pixelAspect|workAreaStart|workAreaDuration|bgColor|` +
				`dropFrame|draft3d|frameBlending|hideShyLayers|preserveNestedFrameRate|preserveNestedResolution|resolutionFactor|` +
				`motionBlurAdaptiveSampleLimit|motionBlurSamplesPerFrame|shutterAngle|shutterPhase)\b`,
			"comp.time.get": `\.(?:time|sourcePointToComp|compPointToSource)\b`,
			"comp.time.set": `\.time\s*=[^=]`,
			"layer.info": `\.(?:parent|hasVideo|hasAudio|audioActive|adjustmentLayer|guideLayer|timeRemapEnabled|effectsActive|hasTrackMatte|isTrackMatte|` +
				`stretch|isNameSet|isNameFromSource|canSetCollapseTransformation|canSetTimeRemapEnabled|collapseTransformation|` +
				`frameBlending|preserveTransparency|threeDPerChar)\b`,
			"layer.activeAt":     `\.(?:activeAtTime|audioActiveAtTime)\s*\(`,
			"layer.sourceRectAt": `\.sourceRectAtTime\s*\(`,
			"layer.toComp":       `\.sourcePointToComp\s*\(`,
			"layer.fromComp":     `\.compPointToSource\s*\(`,
			"ae.properties":      `\b(?:property|transform|sourceText|cameraOption|lightOption|content|changeValueForKeypath)\b`,
			"layer.addSolid":     `\.\s*addSolid\s*\(`,
			"layer.duplicate":    `\.\s*duplicate\s*\(`,
			"layer.rename":       `\.\s*name\s*=[^=]`,
			"layer.remove":       `\.\s*remove\s*\(`,
			"layer.move":         `\.\s*(?:moveBefore|moveAfter|moveToBeginning|moveToEnd)\s*\(`,
		} {
			if regexp.MustCompile(pattern).Match(source) {
				report.Capabilities = append(report.Capabilities, op)
			}
		}
	}
	if regexp.MustCompile(`\.\s*expression\s*=`).Match(source) {
		report.Capabilities = append(report.Capabilities, "expressions.ae")
	}
	if regexp.MustCompile(`\.\s*setParentWithJump\s*\(`).Match(source) {
		report.Capabilities = append(report.Capabilities, "layer.setParent")
	}
	// AE exposes layer switches as properties. A motionBlur read could
	// also refer to the read-only composition flag. Portable calls and
	// metadata snapshots already identify the operation unambiguously.
	if !slices.Contains(report.Globals, "nx") || slices.Contains(report.Globals, "app") || slices.Contains(report.Globals, "nexrender") {
		for _, match := range regexp.MustCompile(`\.\s*(blendingMode|enabled|shy|solo|motionBlur|audioEnabled)\b\s*(==|=|\.)?`).FindAllSubmatch(source, -1) {
			name := string(match[1])
			switch string(match[2]) {
			case ".":
				continue
			case "=":
				report.Capabilities = append(report.Capabilities, "layer."+name+".set")
			default:
				report.Capabilities = append(report.Capabilities, "layer."+name+".get")
				if name == "motionBlur" {
					report.Capabilities = append(report.Capabilities, "comp.info")
				}
			}
		}
	}
	editKeys := regexp.MustCompile(`\.\s*(?:setValueAtKey|setValueAtTime|setValuesAtTimes|removeKey)\s*\(`).Match(source)
	readKeys := regexp.MustCompile(`\.\s*(?:numKeys|keyTime|nearestKeyIndex|keyValue|keyInInterpolationType|keyOutInterpolationType)\b`).Match(source)
	sample := regexp.MustCompile(`\.\s*valueAtTime\s*\(`).Match(source)
	text := regexp.MustCompile(`\b(?:sourceText|Source Text|ADBE Text Document)\b`).Match(source)
	if text {
		if regexp.MustCompile(`\.\s*(?:boxText|pointText|applyFill|applyStroke|boxTextSize|boxTextPos|paragraphCount|composedLineCount|boxOverflow|autoLeading)\b`).Match(source) {
			report.Capabilities = append(report.Capabilities, "text.info")
		}
		if editKeys || readKeys {
			report.Capabilities = append(report.Capabilities, "keys.text.list")
		}
		if editKeys {
			report.Capabilities = append(report.Capabilities, "keys.text.replace")
		}
		if sample {
			report.Capabilities = append(report.Capabilities, "keys.text.valueAt")
		}
	}
	numeric := regexp.MustCompile(`\b(?:cameraOption|lightOption|materialOption|content|effect|mask|maskOpacity|[xyz]Position|[xyz]Rotation|orientation|ADBE (?:Vector|Camera|Light|Material|Mask|Effect))\b`).Match(source)
	if numeric {
		write := editKeys || regexp.MustCompile(`\.\s*setInterpolationTypeAtKey\s*\(`).Match(source)
		if write || readKeys {
			report.Capabilities = append(report.Capabilities, "property.keys.list")
		}
		if write {
			report.Capabilities = append(report.Capabilities, "property.keys.replace")
		}
		if sample {
			report.Capabilities = append(report.Capabilities, "property.valueAt")
		}
	}
	if editKeys && ((!text && !numeric) || regexp.MustCompile(`(?i)\b(?:opacity|position|anchorPoint|anchor point|rotation|scale)\b`).Match(source)) {
		report.Capabilities = append(report.Capabilities, "ae.key")
	}
	slices.Sort(report.Capabilities)
	report.Capabilities = slices.Compact(report.Capabilities)
	return report
}
