# `bao-exec PATH -- COMMAND`: log in to OpenBao with this host's AppRole access
# file, read one KV v2 entry, put its keys into COMMAND's environment only, and
# exec it. Fails closed, with a message naming the address and the cause, and a
# distinct exit code per cause (the table is at the top of bao-exec.sh).
# Mission openbao-secret-delivery, S03; tested by scripts/test-bao-exec.sh, which
# runs the same bao-exec.sh against a dev-mode OpenBao.
#
# Written fresh for S03. The pi-browserbase wrapper it replaces lived only on the
# lab and was never merged; the one detail kept from it is the private
# `mktemp -d` directory that holds the login body and the token header and is
# removed before exec.
#
# runtimeInputs is the whole toolset: curl for the two requests, jq to build the
# login body and parse the answers, coreutils for mktemp/date/wc/cut/tr. bash
# comes from writeShellApplication itself (`mapfile -d` needs bash 4.4+, which
# the Mac's /bin/bash is not). That bash is non-interactive and has no
# `compgen`, so the script uses none.
{
  lib,
  writeShellApplication,
  curl,
  jq,
  coreutils,
}:

let
  runtimeInputs = [
    curl
    jq
    coreutils
  ];
in
writeShellApplication {
  name = "bao-exec";
  inherit runtimeInputs;
  # writeShellApplication prepends the runtime inputs to PATH. bao-exec takes that
  # prefix off again right before exec, so the child sees the caller's PATH and
  # not this script's tools: @RUNTIME_PATH@ is exactly the prefix it added.
  text =
    builtins.replaceStrings [ "@RUNTIME_PATH@" ] [ (lib.makeBinPath runtimeInputs) ]
      (builtins.readFile ./bao-exec.sh);
}
