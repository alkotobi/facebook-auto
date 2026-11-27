# facebook_auto

Daily Facebook Page photo posts with caption.

Flow:
1. `main prompt + special prompt` stored in SQLite (`data/facebook_auto.db`).
2. Run `chatGpt_auto` CLI to generate text + image.
3. Publish photo post to Facebook Page via Graph API.
4. Run manually or via macOS `launchd`.

## Build

```bash
cd go
go build -o ../bin/facebook-auto ./cmd/facebook-auto
```

## Setup

```bash
cd go
../bin/facebook-auto init
../bin/facebook-auto secret set-page --id 100247858758006 --token-stdin   # paste Page token, then Ctrl-D
../bin/facebook-auto secret check

../bin/facebook-auto prompt main set --file ../main_prompt.txt
../bin/facebook-auto prompt special import --file ../prompts.json
../bin/facebook-auto prompt special list
```

`prompts.json`:

```json
[
  {"name":"p01","prompt_text":"...","sort_order":1,"active":true}
]
```

## Run

```bash
../bin/facebook-auto status
../bin/facebook-auto run --count 1 --dry-run
../bin/facebook-auto run --count 1 --post
../bin/facebook-auto run --count 2 --post --delay 60s
```

Default is dry-run unless `--post` is passed. Runs are recorded by `run_date+slot`; posted slots are not re-posted. Cycle advances only after posted runs.

## Schedule (launchd)

```bash
../bin/facebook-auto schedule install --times 09:00,18:00 --count 1 --post
../bin/facebook-auto schedule status
../bin/facebook-auto schedule run-now
../bin/facebook-auto schedule uninstall
```

Logs: `data/logs/launchd.out.log`, `data/logs/launchd.err.log`.

## Notes

- Page token is stored in macOS Keychain service `facebook-auto`.
- `data/`, DB, generated images, logs are gitignored.
- ChatGPT must be logged in in `chatGpt_auto` profile; if ChatGPT asks for verification, run chatGpt_auto headed and retry failed slot.
- Rotate any tokens shared in chat/logs.
