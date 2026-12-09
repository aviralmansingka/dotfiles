#!/usr/bin/env bash

tuicr_parse_args() {
  TUICR_TARGET_DIR="."
  if [[ "${1:-}" != "--" && -n "${1:-}" ]]; then
    TUICR_TARGET_DIR="$1"
    shift
  fi
  if [[ "${1:-}" == "--" ]]; then
    shift
  fi
  TUICR_PASSTHROUGH_ARGS=("$@")
}

tuicr_quote_args() {
  local arg quoted
  for arg in "$@"; do
    printf -v quoted ' %q' "$arg"
    printf '%s' "$quoted"
  done
}

tuicr_stdout_supported() {
  tuicr --help 2>&1 | grep -q -- '--stdout'
}

tuicr_report_stdout_output() {
  local use_stdout="$1"
  local output_file="$2"

  if [[ "$use_stdout" == true ]] && [[ -f "$output_file" ]]; then
    if [[ -s "$output_file" ]]; then
      echo ""
      echo "=== TUICR INSTRUCTIONS ==="
      cat "$output_file"
      echo "=== END TUICR INSTRUCTIONS ==="
    else
      log_info "No instructions exported from tuicr"
      log_info "If you exported to clipboard, paste the instructions here"
    fi
    rm -f "$output_file"
  else
    log_info "If you exported instructions, they are in your clipboard - paste them here"
  fi
}
