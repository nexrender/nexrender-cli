# Operational rules

## Job payloads

- Layer names are case-sensitive. Use the `name` returned by `template layers` as `layerName`.
- Codecs can be given by their short name (`h264_vbr_15mbps`, `prores_422`, `png`, `gif`) or in full (`video_h264_vbr_15mbps`, `image_png`). The API rejects unknown codecs and lists the supported ones.
- `preview: true` and `settings` are mutually exclusive: a job with both is refused with 400 `SETTINGS_PREVIEW_CONFLICT`.
- `settings.multiFrame` turns After Effects Multi-Frame Rendering on (`true`) or off (`false`) for one job. Leave it out to keep the render node's default. Set `false` when a template renders incorrectly with Multi-Frame Rendering.
- `settings.type: "lottie"` exports the template to Lottie instead of rendering a video. Bodymovin's settings go in `settings.lottie`, and `frames`, `codec` and `quality` are refused with it. The output is a zip of a `lottie/` folder. See [api.md](api.md#lottie-export).
- `${secrets.NAME}` is the secret reference form.
- `missingFonts` is a visual-correctness warning: it lists fonts the template uses that match none of the team's uploaded fonts, as family labels such as `Soleil (Regular)`. A render may finish with fallback fonts and still be wrong.
- A `.mogrt` template takes no `template.composition`, in a submitted job or in a nested job, batch row or join clip. Any other nested job needs one.
- `template.src` replaces `template.id`; giving both is refused with `TEMPLATE_SRC_ID_CONFLICT`. For linked After Effects templates `template.name` is required. A linked Lottie template needs `settings.engine: "lottie"`.
- For an ordinary layer edit, `composition` limits the change to that composition. Without it, matching layers in every composition are changed.

## Script assets

Use a `script` asset when changes depend on one another. Keep a working JSX file and its parameter list when migrating. For new code, use `nx` on After Effects and Lottie. A single fixed text or image edit normally needs only a plain asset.

```json
{
  "type": "script",
  "src": "data:text/javascript,nx.text.set(nx.project.root.layer('Title'), nx.params.get('headline'))",
  "parameters": [{ "key": "headline", "value": "Summer sale" }]
}
```

- Check `scripting capabilities --backend ae --json` or `--backend lottie`. Read `.data.enabled` and `.data.capabilities` for isolated operations. A team can still use legacy After Effects while Lottie is isolated. The legacy trust flag applies only to legacy AE. Neither setting is a job parameter.
- Use a public HTTPS URL or inline JavaScript as `src`. `digest` is optional SHA-256 in 64 hex digits. `scripting check --file script.js --json` is an optional local text scan and prints `.data.digest`. No source or URLs are transmitted. Only a render can verify target support.
- Scripts run in asset order, up to 16 per isolated render and 256 KiB per script, 1 MiB total. Pass up to 64 KiB of literal JSON via `parameters`. Use `nx.assets.json(url)` or `nx.assets.image(url)` for public HTTPS resources. Avoid files, native imports, code parameters, secret references and custom uploads on jobs with isolated script assets.
- Use promises, async functions and top-level `await` in isolated scripts. An unhandled rejection or an awaited or returned promise that cannot settle fails the job. Renderer calls stay synchronous and ordered. Avoid timers, imports and `fetch`.
- Keep the AE compatibility helpers (`app`, `nexrender`) in a separate script from `nx` operations. Both can read `NX.get(key)`. Check `nx.capabilities.supports` against the actual target. Wrap only nonessential operations in `nx.optional`. A skipped operation records `FEATURE_SKIPPED`.
- Use `nx.layer` to rename, duplicate, move or remove eligible layers. To add a solid, null or text layer, probe `layer.addSolid`, `layer.addNull` or `layer.addText` with the destination composition. New layers start at ordinal zero. Re-read the layer list after changes and discard handles for removed layers.
- To [add media layers](https://www.nexrender.com/docs/cloud/scripting/portable#add-media-layers), probe `layer.addImage` on the composition and call `nx.layer.addImage(comp, {name:"Logo", source:nx.assets.image(url)})`. For Lottie, use the root composition and video output for sound. One video and up to four audio tracks can play together, including any enabled video soundtrack. Probe `layer.addVideo` and `layer.addAudio` before resolving the matching media with `nx.assets.video(url)` or `nx.assets.audio(url)`. Pass the returned object as `source`. Use Lottie’s optional `options` for trim, timing, looping, fit or volume. Never pass a local path.
- To [create and parent a shape](https://www.nexrender.com/docs/cloud/scripting/portable#create-and-parent-a-shape), probe `layer.addShape` on the composition, then supply a name, closed path of 3 to 128 points with tangent offsets, fill and optional stroke. Finish insertions first. Probe `layer.setParent` on the child. `nx.layer.setParent(child, parent)` preserves local transforms and can change visual position. Pass `null` to detach.
- Use `nx.text.info(layer)` on [static text](https://www.nexrender.com/docs/cloud/scripting/portable#inspect-a-text-layer) after a `text.info` probe. Missing layout metadata, including `boxOverflow`, means unknown.
- For [solid colors and blend modes](https://www.nexrender.com/docs/cloud/scripting/portable#change-a-solid-color-and-blend-mode), probe `solid.color.set` and use `nx.solid.color.set(layer, nx.color.hex("#66CC33"))`. A shared After Effects solid source is read-only. Choose an exact mode name from a supported `nx.capabilities.describe("layer.blendingMode.set", layer).limits.modes` and set it with `nx.layer.blendingMode.set(layer, "multiply")`. Opacity is independent.
- To [discover numeric properties](https://www.nexrender.com/docs/cloud/scripting/portable#discover-numeric-properties), probe `nx.capabilities.supports("property.list", layer)` and call `nx.property.list(layer)` in a script. Each record contains `property`, `dimensions` and `animated`. Probe any edit separately. More than 128 matches fails with `SCRIPT_LIMIT`.
- For numeric properties, probe each operation with `nx.capabilities.supports("property.get", layer, "transform.opacity")` or the corresponding operation name and target. Use `nx.property.info` to inspect dimensions and animation, `get` and `set` for static values and `valueAt` to sample a composition frame. For single-style captions, `nx.keys.text.list` reads the track and `nx.keys.text.replace` overwrites it with 1 to 128 `{frame, value, interpolation:"hold"}` entries in increasing integer frame order. Use `nx.keys.text.valueAt(layer, frame)` to verify a caption.
- For [numeric keyframes](https://www.nexrender.com/docs/cloud/scripting/portable#animate-a-numeric-property), probe `property.keys.list` and `property.keys.replace` against both layer and target. Preserve existing animation unless replacement was requested. `nx.property.keys.replace(layer, target, keys)` takes 1 to 128 strictly increasing integer frame records with the same dimensions and `"linear"` or `"hold"` interpolation. `nx.property.keys.valueAt` uses the `property.valueAt` capability and accepts fractional frames.
- When migrating AE code, preserve one-based indices and seconds. Existing AE collections stay live across `layer.duplicate()`, moves, renames and `remove()`. Check `isValid` for removed handles. Use `frame * comp.frameDuration` for whole-frame captions and numeric keys at NTSC rates. The playhead accepts zero through the composition duration and rounds fractional seeks to the nearest frame. See [AE migration](https://www.nexrender.com/docs/cloud/scripting/migration) for typed properties and eligibility.
- For [AE Source Text keys](https://www.nexrender.com/docs/cloud/scripting/migration#edit-source-text-keys), read `keyValue(index).text` or `valueAtTime(seconds, true).text`. Commit changes with `setValueAtKey` or `setValueAtTime`. Keep a single style and 1 to 128 held keys on whole frames.
- Measure [layer bounds and 2D points](https://www.nexrender.com/docs/cloud/scripting/portable#find-the-center-of-a-layer) before attaching expressions. Use local frames with `nx.layer.sourceRectAt`, `nx.layer.toComp` and `nx.layer.fromComp`. Lottie has fixed bounds for eligible solids, images and precompositions. AE offers a playhead through `nx.comp.time.get` and `nx.comp.time.set`.
- Check [portable operations](https://www.nexrender.com/docs/cloud/scripting/reference) before editing text styles, markers, masks, shapes, effect controls or keyframes. `nx.keys.opacity.replace` replaces a complete track. Attach expressions after ordinary edits. Probe `nx.capabilities.supports("expressions.ae", layer, "transform.opacity")` and use `nx.expressions.set(layer, "transform.opacity", "linear(time, 0, 1, 0, value)")` for a fade. See [expression member support](https://www.nexrender.com/docs/cloud/scripting/expression-support).
- For Lottie input, use a stored template ID or a linked template with `settings.engine: "lottie"`. Choose video or image output. Bodymovin export, AEP output and MOGRT templates are unavailable to isolated scripts.
- Inspect [render settings](https://www.nexrender.com/docs/cloud/scripting/portable#inspect-render-settings) with `nx.comp.info(comp)` and `nx.layer.info(layer)`. Look for `stretch` in percent and `hasTrackMatte` or `isTrackMatte` on eligible layers. Treat an absent flag as unknown. A local scan can suggest both layer and composition capabilities for AE `frameBlending` or `motionBlur` reads. Check which switch the script uses.
- [Embedded formulas](https://www.nexrender.com/docs/cloud/scripting/expressions#embedded-lottie-expressions) need Lottie and scripting access on linked and stored templates. Omit the script asset for a formula-only render. Without scripting access, use animation with ordinary keyframes and no formulas or scripts. Both render routes and template thumbnails enforce isolated expression checks. During processing, the first animation supplies the thumbnail. Only the selected animation and its reachable precompositions may contain supported formulas. Bake unsupported formulas and those in other animations. For `LOTTIE_EMBEDDED_EXPRESSION` inspect job `stats.error` or template `error` even when there is no scripting attempt.
- Preserve imported expression targets during other edits. For example, a [stroke formula](https://www.nexrender.com/docs/cloud/scripting/expressions#animate-a-stroke-in-the-lottie-file) at `shapes[1].w.x` controls `shape.2.strokeWidth`. A digest covers only the script. Check `nx.capabilities.describe("expressions.ae", layer, {property:"transform.opacity", member:"Property.wiggle"})`. If supported, inspect `limits.fidelity` and `limits.approximateMembers` before promising identical motion.
- Inspect `nexrender job show JOB_ID --jq '.data.scripting.attempts[-1]'` for mode, backend, warnings, bounded logs and errors. Keep diagnostics free of sensitive data. Use the finished job's output URL. See [examples and migration](https://www.nexrender.com/docs/cloud/scripting/overview).

## Template uploads

`template upload` performs the complete sequence. It creates the template record, uploads the file to the presigned URL without a Nexrender bearer header, and polls the v3 template endpoint until the template is usable.

Do not reproduce the presigned upload with an authenticated API client. The storage host must not receive the Nexrender token.

## Diagnosis

`job diagnose` is read-only. It combines job state, render logs, the recorded error, missing-font warnings, and available template metadata. Use its evidence before proposing a payload change or resubmission.

Terminal job states include `finished`, `error`, and `manually_cancelled`. A cancelled job shows as `manually_cancelled` but is stored as `error`: filter `job list` by `error` to find it, and its webhook reports `error`. Only retry after identifying the cause and receiving authorization for another paid render.

`job list` shows jobs newest first. `--states` and `--exclude-states` take stored states only (see `nexrender job list --help`); any other value is refused with 400.

Queued jobs and parents waiting for eligible children can be cancelled. Any descendant that has finished, failed or started an ordinary or legacy render can block cancellation. Running isolated scripting attempts can also be cancelled, which prevents them from publishing a result. Ineligible jobs cause `job cancel` to fail with 409 (`state_conflict`).
