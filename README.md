# Nexrender CLI

Render After Effects projects, inspect what happened, and keep work moving from your terminal.

Nexrender CLI is made for people who like a good command line and coding agents that need a safe, predictable way to operate Nexrender. Upload a template, start a render, follow it to completion, or figure out why it failed.

The CLI is the command-line client for [Nexrender Cloud](https://www.nexrender.com/docs/cloud/introduction), the hosted REST API (`https://api.nexrender.com`) that renders Adobe After Effects templates (`.aep`, `.zip`, `.mogrt`) into videos, images, and Lottie animations. You need a Nexrender Cloud account and an API key from the [team dashboard](https://app.nexrender.com/settings/api-tokens). The render nodes run After Effects for you, so you do not install After Effects to use the CLI.

A render can be this simple:

```bash
nexrender job submit --file launch-video.json --wait
```

And a failed render does not need to become an afternoon of tab hunting:

```bash
nexrender job diagnose JOB_ID
```

## Install

macOS, Linux, and WSL:

```bash
curl -fsSL https://raw.githubusercontent.com/nexrender/nexrender-cli/main/scripts/install.sh | sh
```

Windows PowerShell:

```powershell
irm https://raw.githubusercontent.com/nexrender/nexrender-cli/main/scripts/install.ps1 | iex
```

Or install it with Go:

```bash
go install github.com/nexrender/nexrender-cli/cmd/nexrender@latest
```

## Update

Run the installer for your platform again. It replaces the current binary with the latest release and keeps your profiles and credentials. In a terminal it then runs `nexrender setup`, which also refreshes the agent skills. Without a terminal, for example in CI, it runs `nexrender skill update`, which refreshes only the skills the CLI installed earlier.

For a binary-only update on macOS, Linux, or WSL:

```bash
curl -fsSL https://raw.githubusercontent.com/nexrender/nexrender-cli/main/scripts/install.sh | NEXRENDER_SKIP_SETUP=1 sh
```

If you installed with Go:

```bash
go install github.com/nexrender/nexrender-cli/cmd/nexrender@latest
```

## Getting started

Run:

```bash
nexrender setup
```

Setup signs you in if you are not signed in yet: it opens the Nexrender dashboard in your browser, where you log in and pick the team the CLI works in. On a machine without a browser, enter the code it prints at the address it prints, from any other device. The sign-in is saved in your system keyring when possible and renews itself; it also shows under OAuth Apps in the team's settings, where it can be disconnected. Setup then installs the agent skill for the coding agents it finds. Run it again to install the skill for a new agent.

To sign in again or as a member of another team, run `nexrender auth login` (`--device` prints the code only). `nexrender auth logout` signs out.

An API token works too: `nexrender auth login --token` asks for one, and `--token-stdin` reads it from stdin. For CI and sandboxed agents that cannot access your system keyring, expose the API token as `NEXRENDER_API_KEY`:

```bash
export NEXRENDER_API_KEY="..."
nexrender auth status
```

Have more than one Nexrender team or server? Give each one a profile:

```bash
nexrender profile add customer-a
nexrender profile use customer-a
nexrender --profile customer-a job list
```

## Your first render

The full path from an After Effects project to a rendered file.

Upload the template. The command creates the template, uploads the file, and waits until processing finishes. `--jq '.data.id'` prints only the new template id. If the upload fails, the command exits with a non-zero status and the variable holds the error JSON instead:

```bash
TEMPLATE_ID=$(nexrender template upload product-video.aep --name "Product video" --jq '.data.id')
```

List the compositions and layers. Use the names exactly as printed: layer names are case-sensitive.

```bash
nexrender template compositions "$TEMPLATE_ID"
nexrender template layers "$TEMPLATE_ID"
```

Write a job file that names the template and composition and replaces layer content. Replace `TEMPLATE_ID` with the id printed above. `text` changes a text layer, `image` replaces an image layer with a file from a URL:

```json
{
  "template": {
    "id": "TEMPLATE_ID",
    "composition": "main"
  },
  "assets": [
    { "type": "text", "layerName": "title", "value": "Hello World!" },
    { "type": "image", "layerName": "logo", "src": "https://example.com/logo.png" }
  ]
}
```

Check the job locally, then submit it and wait for the result:

```bash
nexrender job submit --file job.json --dry-run
nexrender job submit --file job.json --wait --jq '.data | {id, status, outputUrl}'
```

`--wait` returns when the job reaches `finished`, `error`, or `manually_cancelled`, and exits with `0` in all three cases. Check `status` before you use `outputUrl`, and run `nexrender job diagnose JOB_ID` when it is `error`. The docs list every [asset type](https://www.nexrender.com/docs/cloud/jobs/rendering_basics) and [render setting](https://www.nexrender.com/docs/cloud/jobs/rendering_settings).

## Script an After Effects or Lottie render

Use a [script asset](https://www.nexrender.com/docs/cloud/scripting/overview) in the usual `assets` array. This example replaces a static text layer named `Title` on either renderer with isolated scripting enabled.

```json
{
  "type": "script",
  "src": "data:text/javascript,nx.text.set(nx.project.root.layer('Title'), nx.params.get('headline'))",
  "parameters": [{ "key": "headline", "value": "Summer sale" }]
}
```

You can also put a public HTTPS URL in `src`. Add `digest` only if you want to pin specific bytes. It takes the SHA-256 digest as 64 hexadecimal characters.

```bash
nexrender scripting capabilities --backend ae --json
nexrender scripting capabilities --backend lottie --json
nexrender scripting check --file promo.js --json
nexrender job submit --file job.json --dry-run --jq '.ok'
nexrender job show JOB_ID --jq '.data.scripting.attempts[-1]'
```

Check each renderer independently. A team using legacy After Effects can also have isolated Lottie scripting. Use `settings.engine: "lottie"` for a linked Lottie template, and choose video or image output. An uploaded template ID identifies its renderer. AE defaults to `ae2026`. Use `ae2027` only with a pool that offers that version.

`scripting check` is optional and local. It accepts a file or stdin, computes `.data.digest` from the exact bytes and flags potential migration work. It only inspects text, including comments. Dry-run checks the job payload and digest format, and compares any supplied digest to inline source bytes. Neither runs the script or downloads a file. The worker checks the actual bytes and the selected targets. Isolated scripts can use promises and top-level `await`. Renderer operations run in order. See the [migration guide](https://www.nexrender.com/docs/cloud/scripting/migration) for existing JSX files.

For [layer edits](https://www.nexrender.com/docs/cloud/scripting/portable#edit-the-layer-order), keyframes and other [portable operations](https://www.nexrender.com/docs/cloud/scripting/reference), check `nx.capabilities.supports` against the actual composition or layer. Attach [expressions](https://www.nexrender.com/docs/cloud/scripting/expressions) after completing those edits.

To [add media layers](https://www.nexrender.com/docs/cloud/scripting/portable#add-media-layers), check `layer.addImage` on the composition before loading the image. Use `nx.layer.addImage(comp, {name: "Logo", source: nx.assets.image(url)})` on After Effects or Lottie. On either renderer check `layer.addVideo` and `layer.addAudio` separately. On Lottie, use the root composition, one video and up to four sound tracks, including any enabled video audio. Select video output for sound. Only load optional media when the renderer supports the operation.

To [draw and parent a shape](https://www.nexrender.com/docs/cloud/scripting/portable#create-and-parent-a-shape), check `layer.addShape` on the composition and `layer.setParent` on the child. Parenting preserves local transforms, so the child may move. Use `nx.text.info(title)` to [inspect static text](https://www.nexrender.com/docs/cloud/scripting/portable#inspect-a-text-layer) and treat missing layout metrics as unknown.

To [recolor and blend solids](https://www.nexrender.com/docs/cloud/scripting/portable#change-a-solid-color-and-blend-mode), probe `solid.color.set` on the actual layer. A shared After Effects solid source is read-only. Read `limits.modes` from a successful `nx.capabilities.describe("layer.blendingMode.set", layer)` and pass an exact name such as `"softLight"`.

Use `nx.property.list(layer)` to [discover numeric properties](https://www.nexrender.com/docs/cloud/scripting/portable#discover-numeric-properties) and `nx.property.info(layer, path)` to inspect one of them. Check each operation on the selected layer and path before editing. `nx.property.valueAt` samples animation without replacing it. The [caption example](https://www.nexrender.com/docs/cloud/scripting/portable#change-a-caption-at-a-frame) uses `nx.keys.text.replace` to change the title at frame 15 while preserving its style.

To [animate a stroke width](https://www.nexrender.com/docs/cloud/scripting/portable#animate-a-numeric-property), check `property.keys.list` and `property.keys.replace` against the layer and target. Inspect the old track before overwriting it. The CLI reports `nx.property.keys.valueAt` as `property.valueAt` because both sample the same property. Migrating [AE numeric keyframes](https://www.nexrender.com/docs/cloud/scripting/migration#animate-a-numeric-ae-property) requires whole-frame times in seconds. Use `frame * comp.frameDuration` at NTSC rates.

Use [layer geometry](https://www.nexrender.com/docs/cloud/scripting/portable#find-the-center-of-a-layer) to measure a 2D layer in source pixels and convert points to composition space at a frame. Existing AE scripts can [edit Source Text keys](https://www.nexrender.com/docs/cloud/scripting/migration#edit-source-text-keys) using seconds and one-based indices.

Use `nx.comp.info(comp)` and `nx.layer.info(layer)` to [inspect render settings](https://www.nexrender.com/docs/cloud/scripting/portable#inspect-render-settings). Matte flags and time stretch are optional. For AE `frameBlending` or `motionBlur` reads, a local scan can suggest both composition and layer capabilities. These switches are separate.

For animation, check [expression fidelity](https://www.nexrender.com/docs/cloud/scripting/expressions#check-expression-fidelity) in the script. Lottie samples supported operations, including deterministic approximations of random and wiggle. A script digest covers only that script.

### Render a Lottie template with embedded expressions

[Embedded formulas](https://www.nexrender.com/docs/cloud/scripting/expressions#embedded-lottie-expressions) need Lottie and scripting access. No script asset or execution flag is needed. With scripting disabled, Lottie animations without formulas or scripts still work. For a linked input, save this as `badge-job.json` and replace the example URL.

```json
{
  "template": { "src": "https://assets.example.com/badge.json" },
  "settings": { "engine": "lottie", "type": "video", "quality": "draft" }
}
```

```bash
nexrender scripting capabilities --backend lottie --jq '.data.enabled'
nexrender job submit --file badge-job.json --dry-run --jq '.ok'
```

The dry run checks the payload locally. During processing, the worker checks the input, samples eligible formulas in isolation and sends ordinary animation values to the renderer. The same rules apply to both render routes and to `template upload`. Use `template.id` for a stored animation and omit `settings.engine`.

Supported formulas can control transforms, Source Text, shape properties, masks and selected effect parameters. See the [stroke animation example](https://www.nexrender.com/docs/cloud/scripting/expressions#animate-a-stroke-in-the-lottie-file).

In an archive, only the selected animation and its reachable precompositions can contain supported formulas. During upload, the first animation supplies the thumbnail. Use `template.composition` to select the animation to render. Bake formulas in all other animations into keyframes. For `LOTTIE_EMBEDDED_EXPRESSION`, run `nexrender job diagnose JOB_ID` and check scripting access and formula support. Inspect `.data.stats.error` on `job show --json` even if `scripting.attempts` is absent. A successful isolated inspection without script assets reports zero operations even when it samples formulas. HTTP 503 with `SCRIPTING_UNAVAILABLE` means no qualified worker pool is available, even for an animation without formulas.

## Put Nexrender to work

See what is rendering:

```bash
nexrender job list
nexrender job show JOB_ID
nexrender job logs JOB_ID
```

Check a job before spending render time, then send it off:

```bash
nexrender job submit --file job.json --dry-run
nexrender job submit --file job.json --wait
```

`--dry-run` checks the payload locally. The API runs its own checks when you submit, so it can still refuse a payload that passed.

Export a Lottie animation instead of a video by setting `settings.type` to `"lottie"` and passing Bodymovin's settings in `settings.lottie` (see [Lottie export](https://www.nexrender.com/docs/cloud/jobs/initiating_renders#lottie-export)). The output is a zip of a `lottie/` folder.

Bring in a new After Effects template and learn what is inside it:

```bash
nexrender template upload product-video.aep --name "Product video"
nexrender template compositions TEMPLATE_ID
nexrender template layers TEMPLATE_ID
```

Download the project into the current directory, choose its filename, or ask for the temporary URL:

```bash
nexrender template download TEMPLATE_ID
nexrender template download TEMPLATE_ID --output product-video.aep
nexrender template download TEMPLATE_ID --url
```

Work with a whole batch:

```bash
nexrender batch submit --file campaign.json --dry-run
nexrender batch submit --file campaign.json
nexrender batch wait BATCH_ID
```

To make a batch safe to resubmit, give it a `batchId` (a ULID you choose) and, optionally, each job a unique `batchItemId`. Submitting the same file again creates only the jobs that are missing. Wait until the first attempt has finished on the server first: a local timeout is not enough, so check `nexrender batch show BATCH_ID` until it stops changing.

Fonts and encrypted secrets are along for the ride too:

```bash
nexrender font upload Inter-Bold.ttf
nexrender secret set MAPBOX_TOKEN
```

Every command acts on the Nexrender team connected to the active API key. `nexrender team show` tells you which team that is and, during a trial, how many jobs are left and when the trial ends.

## Let an agent drive

The CLI ships with a Nexrender skill for coding agents. `nexrender setup` installs it for Claude Code and Codex when it finds them, or you can choose an agent yourself:

```bash
nexrender skill install --agent codex
nexrender skill install --agent claude
nexrender skill install --agent agents   # ~/.agents/skills, for other agents
```

The installed copy does not change when the CLI updates. `nexrender setup` and `nexrender skill install` refresh every copy the CLI installed earlier, and `nexrender skill update` refreshes those copies without installing anywhere new.

Then ask for the outcome you want:

> Upload `intro.aep`, wait until it is ready, and tell me its compositions and layer names.

> Submit `job.json`, follow the render, and show me the output when it finishes.

> Diagnose job `abc123`. Do not change or cancel anything.

The skill teaches the agent when to validate first, when confirmation is required, and how to keep credentials away from logs and presigned upload links. The standalone [nexrender-skill](https://github.com/nexrender/nexrender-skill) remains available for agents that cannot install or run the CLI.

## Made for scripts, too

Ask for JSON explicitly, or pipe a command and get JSON automatically:

```bash
nexrender job list --json
nexrender job list | jq '.data'
```

There is also a built-in jq filter for compact agent workflows:

```bash
nexrender job list --jq '.data[] | {id, status}'
nexrender template list --quiet --jq '.[].id'
```

Explore what the installed version can do without scraping help text:

```bash
nexrender commands --json
nexrender schema createJob --json
```

Create, cancel, delete, and upload operations are never retried after an ambiguous network failure. Destructive commands ask before acting unless you pass `--yes`.

With `--json` or `--jq`, a failure prints `{"ok": false, "error": {"code": "...", "message": "..."}}`. The exit status tells scripts what kind of failure it was:

| Exit | Meaning |
| --- | --- |
| `0` | Success |
| `2` | Usage error, such as a wrong flag or an invalid `--jq` expression |
| `3` | Authentication failed or no API key is configured |
| `4` | Not found |
| `5` | Conflict, a declined confirmation, or failed template processing |
| `6` | Network error |
| `7` | Server error, or an API response the CLI does not map to another code |
| `8` | Timed out, while waiting or on the API side |
| `9` | Validation failed, in the local checks or by the API |

When an authenticated team's scripting permission is off, the API returns HTTP 403 with `SCRIPTING_DISABLED`. The CLI reports `scripting_disabled` with exit 9. Check the team's settings before submitting another job.

## Help

Start broad, then zoom in:

```bash
nexrender --help
nexrender job --help
nexrender job submit --help
nexrender doctor
```
