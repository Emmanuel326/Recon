# recon

Structured web intelligence pipeline.  
Fetch. Extract. Enrich. Diff. Synthesize.  
Single binary. Zero external services.

---

## SYNOPSIS

    reconctl run    --config=<file>
    reconctl status --job=<id>
    reconctl logs   --job=<id>
    reconctl diff   --job-a=<id> --job-b=<id>
    reconctl brief  --job=<id> [--interactive]
    reconctl export --job=<id> [--format=json] [--with-chat]
    reconctl resume --job=<id>

    recontui run    --config=<file>
    recontui attach --job=<id>

---

## DESCRIPTION

recon accepts a YAML manifest describing one or more web targets.
Each target carries a URL, a goal, an output schema, and a browser
profile. recon fans out parallel workers via the TinyFish API,
scrapes live web content, extracts structured JSON per target schema,
classifies signals, and persists every state transition to an
embedded BBolt database.

Jobs survive crashes. Any incomplete job is resumable from its last
known state. Every task attempt is auditable. No worker runs forever.
No API key is ever written to disk or logs.

Two binaries ship from the same codebase:

    reconctl    scriptable, pipeable, CI/CD and cron friendly
    recontui    interactive terminal UI, attach and detach like tmux

---

## PIPELINE

Each job moves through five discrete stages:

    FETCH       fan out TinyFish scrape calls across worker pool
                parallel goroutines, exponential backoff, typed errors

    EXTRACT     LLM structured JSON extraction per target
                goal and output schema driven by YAML manifest
                deterministic, temperature 0

    ENRICH      LLM signal classification on extracted data
                hiring velocity, pricing trend, product momentum
                risk signals, opportunity flags

    DIFF        pure Go comparison of any two job runs
                flat JSON diffing, dot-notation field paths
                significance classification: high | medium | low

    SYNTHESIZE  narrative intelligence brief
                YAML mode:        unattended, reproducible
                interactive mode: REPL session against job results

Every stage persists independently to BBolt.
A failed synthesis does not re-trigger a fetch.
Resume from any stage.

---

## INSTALLATION

    git clone https://github.com/Emmanuel326/recon
    cd recon
    cp .env.example .env
    # fill in TINYFISH_API_KEY and OPENAI_API_KEY in .env

Load environment before running:

    export $(cat .env | xargs)

Run without installing:

    go run ./cmd/reconctl --help
    go run ./cmd/recontui --help

Build binaries:

    go build -o reconctl ./cmd/reconctl
    go build -o recontui ./cmd/recontui

---

## ENVIRONMENT

    TINYFISH_API_KEY    required — TinyFish scrape API key
                        obtain from https://tinyfish.ai

    OPENAI_API_KEY      required for extract, enrich, synthesize
                        obtain from https://platform.openai.com

Keys are read from environment at runtime.
They are never written to disk, logs, or process arguments.
Set them in .env and load with export $(cat .env | xargs).
Do not commit .env.

---

## MANIFEST FORMAT

    job:
      name:    "competitor-monday"
      workers: 4
      synthesizer:
        context: "B2B SaaS company in project management"
        focus:   ["pricing", "hiring", "product launches"]
        tone:    "executive"
        prompt:  ""   # optional override

    targets:
      - url:  "https://stripe.com/pricing"
        goal: "Extract all pricing tiers, amounts, and features"
        output:
          schema:
            tiers:    array
            amounts:  array
            features: array
        browser:
          profile:    default
          javascript: true

      - url:  "https://linear.app/careers"
        goal: "Extract all open job listings and departments"
        output:
          schema:
            roles:       array
            departments: array
            locations:   array
        browser:
          profile:    stealth
          javascript: true

      # external target list
      - $file: "./targets/fintech.yaml"

Field reference:

    job.name          string    required
    job.workers       int       required, 1–50
    job.synthesizer   block     optional

    target.url        string    required
    target.goal       string    required, instruction to TinyFish
    target.output     block     optional, drives LLM extraction schema
    target.browser    block     optional
    target.$file      string    path to external target list YAML
                                resolved relative to manifest location

---

## COMMANDS

### reconctl run

Run a full pipeline job from a YAML manifest.

    reconctl run --config=recon.yaml

Flags:

    -c, --config string    path to YAML manifest  (required)

Stages run in order: fetch → extract → enrich.
Enrich failure is non-fatal. Job ID is printed to stdout on start.
Use the printed job ID for all subsequent commands.

---

### reconctl status

Print job state and task summary.

    reconctl status --job=<id>

Flags:

    --job string    job ID  (required)

Output:

    job:     competitor-monday-1741234567
    name:    competitor-monday
    state:   complete
    created: 2026-03-12 09:00:00
    tasks:   8
      done:   7
      failed: 0
      dead:   1

---

### reconctl logs

Print per-task audit log for a job.

    reconctl logs --job=<id>

Flags:

    --job string    job ID  (required)

Output includes URL, state, stage, attempt count, and error if any.

---

### reconctl diff

Compare extracted data between two job runs.

    reconctl diff --job-a=<id> --job-b=<id>

Flags:

    --job-a string    baseline job ID    (required)
    --job-b string    comparison job ID  (required)

Output:

    diff: competitor-monday-1741234567 → competitor-tuesday-1741320967
    total changes: 3

    ● https://stripe.com/pricing
      [high  ] pricing.pro_tier: $49 → $59
      [high  ] jobs.engineering: 12 → 18

    ~ https://notion.so/product  no changes

    ● https://linear.app/careers
      [high  ] jobs.sales: 2 → 7

---

### reconctl brief

Generate an intelligence brief from job results.

    reconctl brief --job=<id>
    reconctl brief --job=<id> --interactive

Flags:

    --job string          job ID           (required)
    --interactive bool    open REPL mode   (default false)

Default (no flag): reads synthesizer block from YAML manifest.
Runs immediately. No human in the loop. Suitable for cron.

Interactive: opens a REPL session against persisted job results.
Type any question. Type q to exit. Session is saved to job log.

    > Which competitor raised prices recently?
    > Who is hiring the most engineers?
    > q

---

### reconctl export

Export job results to stdout.

    reconctl export --job=<id>
    reconctl export --job=<id> --format=json
    reconctl export --job=<id> --format=json --with-chat

Flags:

    --job string         job ID                      (required)
    --format string      text | json                 (default text)
    --with-chat bool     include chat session        (default false)

Pipe to jq for structured querying:

    reconctl export --job=<id> --format=json | jq .

---

### reconctl resume

Resume an incomplete or crashed job from last known state.

    reconctl resume --job=<id>

Flags:

    --job string    job ID  (required)

Skips tasks already in done state.
Re-runs pending, failed, retrying, and dead tasks only.
Safe to run multiple times.

---

### recontui run

Run a job with live interactive TUI.

    recontui run --config=recon.yaml

Flags:

    -c, --config string    path to YAML manifest  (required)

TUI controls during job:

    ↑ ↓       navigate task list
    r         retry selected task
    x         cancel selected task
    p         pause job
    q         quit TUI — job continues in background

On job completion the TUI prompts:

    Use YAML synthesizer prompt? [y/n]

    y    runs YAML synthesizer config immediately
    n    opens interactive chat session
    q    skip synthesis and quit

Chat session controls:

    enter    send message
    q        exit chat, save session, quit

---

### recontui attach

Attach TUI to a job started by reconctl or a detached recontui.

    recontui attach --job=<id>

Flags:

    --job string    job ID  (required)

Reads job state from BBolt. Displays last known task states.
Equivalent to tmux attach for recon jobs.

---

## RELIABILITY

recon provides the following guarantees:

    1.  Every state change is persisted before it is actioned.
        A crash between transitions leaves the job in its last
        known valid state.

    2.  No worker runs forever.
        Every TinyFish call runs under a 30 second context timeout.
        A hung worker is cancelled. The task is marked failed.

    3.  Every error is classified.
        Retryable:  429 rate limit, 503 unavailable
        Permanent:  400 bad request, 404 not found, 401 unauthorised
        Permanent errors are not retried. They fail fast.

    4.  Exponential backoff on retryable errors.
        Intervals: 2s, 4s, 8s. Three attempts before dead.

    5.  Any crashed job is resumable.
        reconctl resume --job=<id>
        Pipeline resumes from last persisted stage.

    6.  Full audit trail.
        Every task attempt, state transition, and error is
        readable via reconctl logs --job=<id>

---

## SECURITY

    API keys are read from environment variables only.
    They are never passed as command arguments.
    They are never written to disk or included in logs.
    BBolt database file is created with mode 0600.
    $file pointers in manifests are path-traversal checked.
    All file paths are cleaned before use.

---

## STORAGE

recon stores all state in a single BBolt file:

    recon.db

Created in the working directory on first run.
Three buckets:

    jobs      one record per job
    tasks     one record per task per job
    briefs    one record per chat session per job

Back up recon.db to preserve job history.
Delete recon.db to start fresh.

---

## EXAMPLE WORKFLOW

    # monday run
    export $(cat .env | xargs)
    reconctl run --config=competitors.yaml
    # job: competitor-monday-1741234567

    # check progress
    reconctl status --job=competitor-monday-1741234567

    # tuesday run
    reconctl run --config=competitors.yaml
    # job: competitor-tuesday-1741320967

    # diff the two runs
    reconctl diff \
      --job-a=competitor-monday-1741234567 \
      --job-b=competitor-tuesday-1741320967

    # generate brief
    reconctl brief --job=competitor-tuesday-1741320967

    # interactive session
    reconctl brief --job=competitor-tuesday-1741320967 --interactive

    # export for downstream processing
    reconctl export \
      --job=competitor-tuesday-1741320967 \
      --format=json | jq .

    # run with TUI
    recontui run --config=competitors.yaml

    # attach to background job
    recontui attach --job=competitor-tuesday-1741320967

---

## DEPENDENCIES

    go.etcd.io/bbolt              embedded key-value store
    github.com/spf13/cobra        CLI framework
    github.com/charmbracelet/bubbletea   TUI framework
    github.com/charmbracelet/lipgloss    terminal styling
    gopkg.in/yaml.v3              YAML parsing

All dependencies are vendored via go modules.
No external services required beyond TinyFish and OpenAI APIs.

---

## FILES

    recon.db          BBolt state database
    .env              API keys — do not commit
    .env.example      key template — safe to commit
    .gitignore        excludes .env and recon.db

---

## AUTHORS

Built for the TinyFish Hackathon 2026.
github.com/Emmanuel326/recon
