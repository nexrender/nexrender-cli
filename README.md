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
nexrender font upload Brand-Medium.otf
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

## Help

Start broad, then zoom in:

```bash
nexrender --help
nexrender job --help
nexrender job submit --help
nexrender doctor
```
