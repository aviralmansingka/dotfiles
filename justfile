default:
    @just --list

switch *flags:
    scripts/switch {{flags}}

switch-build *flags:
    scripts/switch --build {{flags}}

pi-bump version:
    scripts/pi-bump {{version}}

sandbox *flags:
    scripts/sandbox up {{flags}}

sandbox-list:
    scripts/sandbox list

sandbox-down *args:
    scripts/sandbox down {{args}}

secrets-edit file:
    sops {{file}}

secrets-rotate file:
    sops rotate --in-place {{file}}

secrets-check:
    python3 scripts/sops-check.py

secrets-import *sources:
    python3 scripts/sops-import-env.py {{sources}}

secrets-import-dry *sources:
    python3 scripts/sops-import-env.py --dry-run {{sources}}

bao-rotate host:
    python3 scripts/bao-rotate.py {{host}}

bin_dir := env("BIN_DIR", home_directory() / ".local/bin")

build: build-mission build-quicknote build-rataflow-view

build-mission:
    mkdir -p {{bin_dir}}
    cd go/mission && GOTOOLCHAIN=local go build -trimpath -o bin/mission ./cmd/mission
    mv -f go/mission/bin/mission {{bin_dir}}/mission
    @echo "built {{bin_dir}}/mission"

build-quicknote:
    mkdir -p {{bin_dir}}
    cd go/quicknote && GOTOOLCHAIN=local go build -trimpath -o bin/quicknote ./cmd/quicknote
    mv -f go/quicknote/bin/quicknote {{bin_dir}}/quicknote
    @echo "built {{bin_dir}}/quicknote"

modal_dir := "infra/modal/mission"

# The mission binary the Modal images copy in (linux/amd64, static).
modal-build:
    mkdir -p {{modal_dir}}/bin
    cd go/mission && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -trimpath -o ../../{{modal_dir}}/bin/mission ./cmd/mission
    install -D -m 0644 pi/.pi/agent/extensions/opengateway.ts {{modal_dir}}/bin/pi/opengateway.ts
    install -D -m 0644 pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md {{modal_dir}}/bin/agents/mission-commander.md
    @echo "built {{modal_dir}}/bin/mission"

modal-deploy: modal-build
    cd {{modal_dir}} && modal deploy app.py

modal-secrets env="":
    python3 {{modal_dir}}/cloud.py secrets {{env}}

modal-smoke *args: build-mission
    url=$(python3 {{modal_dir}}/cloud.py api-url) && MISSION_BUS="$url" {{bin_dir}}/mission doctor {{args}}

modal-test:
    python3 scripts/test-modal-mission.py

mission-cloud-init *args:
    scripts/mission-cloud init {{args}}

mission-cloud-github-app *args:
    scripts/mission-cloud github-app {{args}}

mission-cloud-linear: build-mission
    MISSION_BIN={{bin_dir}}/mission scripts/mission-cloud linear

mission-cloud-token:
    scripts/mission-cloud token

mission-cloud-deploy: build-mission
    MISSION_BIN={{bin_dir}}/mission scripts/mission-cloud deploy

mission-remote:
    scripts/mission-cloud remote

mission-lab-init:
    scripts/mission-lab init

build-rataflow-view:
    cargo build --release --locked --manifest-path rataflow/Cargo.toml
    @echo "built rataflow/target/release/rataflow-view"
