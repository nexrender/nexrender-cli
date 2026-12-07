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
- `template.src` replaces `template.id`; giving both is refused with `TEMPLATE_SRC_ID_CONFLICT`. With `template.src`, `template.name` is required.
- An asset's `composition` limits the change to that composition. Without it, matching layers in every composition are changed.

## Template uploads

`template upload` performs the complete sequence. It creates the template record, uploads the file to the presigned URL without a Nexrender bearer header, and polls the v3 template endpoint until the template is usable.

Do not reproduce the presigned upload with an authenticated API client. The storage host must not receive the Nexrender token.

## Diagnosis

`job diagnose` is read-only. It combines job state, render logs, the recorded error, missing-font warnings, and available template metadata. Use its evidence before proposing a payload change or resubmission.

Terminal job states include `finished`, `error`, and `manually_cancelled`. A cancelled job shows as `manually_cancelled` but is stored as `error`: filter `job list` by `error` to find it, and its webhook reports `error`. Only retry after identifying the cause and receiving authorization for another paid render.

`job list` shows jobs newest first. `--states` and `--exclude-states` take stored states only (see `nexrender job list --help`); any other value is refused with 400.

A job can be cancelled while it is queued, or while it waits for its child jobs and no job below it, at any level, has started. Otherwise `job cancel` fails with 409 (`state_conflict`) and nothing is cancelled.
