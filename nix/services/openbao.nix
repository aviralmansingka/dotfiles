# OpenBao on the lab: one user unit, one rendered config, one snapshot pair.
#
# The shape is decided by the preflight facts in docs/secrets.md ("OpenBao
# preflight — lab facts"): the lab's login user keeps a session open (Linger=yes)
# but has neither root nor passwordless sudo, so the server is a
# `systemd.user.services` unit — not a system service, and not a NixOS module
# (every host in this fleet is a standalone Home Manager configuration).
#
# The confinement a system unit would carry is unavailable here: `ProtectSystem`,
# `PrivateTmp`, `ProtectHome`, `RestrictAddressFamilies`, `MemoryDenyWriteExecute`
# and a capability bounding set are all root-side settings, and a user manager
# applies none of them. What is left is a small, legible unit plus a config file
# a human can read in one screen.
#
# Two of the settings below are consequences of the same fact, worth naming:
#
#   - `disable_mlock = true` is not a preference. mlock needs CAP_IPC_LOCK, a
#     user unit holds no capabilities, and OpenBao refuses to start when it
#     cannot lock memory. The trade is that the server's heap can be swapped;
#     on a single-user lab box with no swap pressure that is the honest cost.
#   - every port is above 1024 — 8200/8201 were free on the lab when the
#     preflight checked, and 8210/8211 are the tailnet hop's pair — so binding
#     them needs no privilege either.
#
# Unsealing is a separate script (`openbao-unseal`, S03), run by the boot oneshot
# `openbao-unseal.service` and, since S06, by the server's own ExecStartPost, so
# a restart of the server ends unsealed too. `bao operator init` output is
# custody material: the five shares live in secrets/homelab.yaml and in
# 1Password, and no file this module renders contains one. The script runs
# unattended custody — approved by
# the human for this mission and recorded in docs/secrets.md, "Unattended
# unseal" — by reading the sops-deployed escrow and posting each share to
# `POST /v1/sys/unseal` on stdin, so no share ever appears in argv or in a
# process environment.
{
  config,
  lib,
  pkgs,
  ...
}:

let
  home = config.home.homeDirectory;
  configDir = "${config.xdg.configHome}/openbao";
  # Both under ~/.local on purpose: the raft directory is durable *data* and the
  # audit log and snapshots are *state*. Neither is host-state under a fleet
  # convention that could move, so the paths are absolute in the config file and
  # in the units — HCL expands neither `~` nor XDG variables.
  dataDir = "${home}/.local/share/openbao";
  stateDir = "${home}/.local/state/openbao";

  # Two loopback listeners, and the reason there are two. Remote clients reach
  # OpenBao through `tailscale serve` (openbao-serve.service below), which ends
  # TLS at the tailnet certificate and forwards plain HTTP over loopback. For the
  # audit log to name the real caller, the listener Serve forwards to has to
  # trust Serve's X-Forwarded-For — and it then has to *require* that header, or
  # the trust means nothing. A client on this host sends no such header, so it
  # needs a listener that does not ask for one. Hence:
  #
  #   local      127.0.0.1:8200  no forwarded-for settings. The CLI on this host
  #                              (BAO_ADDR), the unseal oneshot, the snapshot
  #                              timer, the agents/fleet-token scripts and the
  #                              fleet provisioner (`openbao.address` in its
  #                              service.yaml) all stay here, unchanged.
  #   forwarded  127.0.0.1:8210  Serve's backend and nothing else. A request
  #                              without X-Forwarded-For, or from a peer other
  #                              than 127.0.0.1, is refused with 400.
  localAddr = "127.0.0.1:8200";
  localClusterAddr = "127.0.0.1:8201";
  forwardedAddr = "127.0.0.1:8210";
  # Explicit, so it is visible: OpenBao binds a cluster port for every tcp
  # listener, defaulting to the API port + 1 when this is unset.
  forwardedClusterAddr = "127.0.0.1:8211";
  localUrl = "http://${localAddr}";

  # The tailnet side of the hop: https://<homelab tailnet name>:8200.
  servePort = 8200;

  # Every unit in this tree starts with the profile on PATH, so a tool the
  # profile owns resolves instead of falling through to an apt copy.
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";

  # The admin age recipient, READ from .sops.yaml rather than copied into this
  # file. The rule that owns secrets/homelab.yaml lists the admin key first on
  # its `age:` block (.sops.yaml's header comment says every rule carries it, and
  # docs/secrets.md names it as the first entry), so the first `age1…` value
  # after that rule's `path_regex` line is the admin key. A parse that finds
  # nothing throws at evaluation time: a snapshot encrypted to the wrong person
  # is worse than a switch that stops.
  sopsLines = lib.splitString "\n" (builtins.readFile ../../.sops.yaml);

  afterHomelabRule =
    let
      drop =
        lines:
        if lines == [ ] then
          [ ]
        else if
          lib.hasInfix "path_regex" (builtins.head lines)
          && lib.hasInfix "secrets/homelab" (builtins.head lines)
        then
          lines
        else
          drop (builtins.tail lines);
    in
    drop sopsLines;

  # Trim the YAML indentation and the rule's trailing comma; an age recipient
  # has no internal whitespace, so stripping it everywhere is safe.
  recipientValue = line: lib.replaceStrings [ " " "\t" "," "\r" ] [ "" "" "" "" ] line;

  adminRecipient =
    let
      found = lib.lists.findFirst (line: lib.hasPrefix "age1" (recipientValue line)) null afterHomelabRule;
    in
    if found == null then
      throw "nix/services/openbao.nix: no age recipient found after the secrets/homelab.yaml rule in .sops.yaml"
    else
      recipientValue found;

  configText = ''
    # Rendered by Home Manager from nix/services/openbao.nix at every switch. An
    # edit on the host is overwritten; change the module instead. The unit names
    # this file as a reload trigger, so a change here is followed by a SIGHUP
    # rather than waiting for the next restart.

    ui = false

    # A user unit holds no capabilities, and mlock needs CAP_IPC_LOCK, so OpenBao
    # will not start with mlock enabled and unable. See the module header for the
    # trade this accepts.
    disable_mlock = true

    # api_addr stays on the local listener, although remote clients use
    # https://<homelab tailnet name>:${toString servePort}. It is what a node
    # advertises to other nodes for client redirection, and what plugin
    # backends call back into. This is one node, so there is no standby to
    # redirect from, and a plugin call sent out through Serve would hairpin onto
    # the forwarded listener. Remote clients set BAO_ADDR themselves and are
    # never redirected.
    api_addr     = "${localUrl}"
    cluster_addr = "http://${localClusterAddr}"

    # Every listener binds 127.0.0.1, so no plaintext leaves the loopback
    # interface. TLS for remote clients ends in tailscaled, at the tailnet
    # certificate `tailscale serve` holds; the only plaintext hop is tailscaled
    # to the forwarded listener, over loopback. Nothing here binds the tailnet
    # address or 0.0.0.0, so the tailnet ACL decides who reaches Serve's port.

    # local: clients on this host. No forwarded-for settings, so a request is
    # attributed to its own loopback peer (127.0.0.1 in the audit log).
    listener "tcp" {
      address         = "${localAddr}"
      cluster_address = "${localClusterAddr}"
      tls_disable     = true
    }

    # forwarded: `tailscale serve`'s backend only. tailscaled *sets*
    # X-Forwarded-For to the caller's tailnet address (one value, never an
    # append; the client's own header is stripped first — docs/secrets.md,
    # "OpenBao on the tailnet"), so hop_skips stays at its default 0 and the
    # audit log's remote_address is that tailnet address. A request from any
    # peer but 127.0.0.1, or without the header, is refused rather than served
    # under the proxy's address.
    listener "tcp" {
      address                               = "${forwardedAddr}"
      cluster_address                       = "${forwardedClusterAddr}"
      tls_disable                           = true
      x_forwarded_for_authorized_addrs      = "127.0.0.1"
      x_forwarded_for_reject_not_present    = true
      x_forwarded_for_reject_not_authorized = true
    }

    # The audit device is declarative, not an API call: OpenBao 2.7 refuses
    # `bao audit enable` outright ("cannot enable audit device via API; use
    # declarative, config-based audit device management instead"), and a stanza
    # here is the better contract anyway — it is in the flake, so every switch
    # re-asserts it and no operator has to remember a one-time command. The
    # device is attached when the node becomes active (unsealed), so it shows up
    # in `bao audit list` after every unseal, and it is blocking: if this file
    # cannot be opened the server refuses to serve rather than run unaudited.
    audit "file" "file" {
      description = "audit log, one JSON record per request"
      options {
        file_path = "${stateDir}/audit.log"
      }
    }

    # Integrated storage. One node: the lab is one host and there is no second
    # machine to form a quorum with. The path is host state — outside the Nix
    # store and outside the repo — so the snapshot timer below is its backup, not
    # git.
    storage "raft" {
      path    = "${dataDir}/raft"
      node_id = "homelab"
    }
  '';

  # The one capability openbao-snapshot.service needs: `bao operator raft
  # snapshot save` reads this endpoint and nothing else. Rendered beside the
  # config so the operator loads it from a file the flake owns, not from a
  # heredoc in a runbook that can drift.
  snapshotPolicy = ''
    # Loaded once, by the operator, right after init:
    #   bao policy write openbao-periodic-snapshot ${configDir}/policies/periodic-snapshot.hcl
    # It backs the periodic token that secrets/homelab.yaml holds as
    # `openbao-snapshot-token` (docs/secrets.md, "Runbook 5 — OpenBao on the lab").
    path "sys/storage/raft/snapshot" {
      capabilities = ["read"]
    }
  '';

  # The fleet provisioning service's own identity: the policy its management
  # token (`~/.config/fleet-provision/openbao-token`) carries. It is declared
  # here, next to the snapshot policy, for the reason the whole file exists — a
  # policy that lives only on the cluster drifts from the code that depends on
  # it. That is the shape of the defect this policy closes: the service's own
  # teardown calls `LIST auth/token/accessors` (sudo), `revoke-accessor`, and
  # `DELETE auth/approle/role/fleet-host-<id>`, and the token it read had none of
  # them, so every teardown failed with `403 permission denied` while a human
  # fixed the cluster by hand (artifacts/006/step-04.md §10.2).
  #
  # Every capability below is one the service already exercises, so the policy is
  # a superset of the grant it replaces rather than a widening. That grant was
  # `fleet-run`, which lived only on the cluster and was hand-edited each time a
  # teardown failed: it carries `list` on `auth/token/accessors` but no `sudo` on
  # it, and `update` without `sudo` on `lookup-accessor`/`revoke-accessor`, so the
  # ACL guard still refused those endpoints. This document supersedes `fleet-run`
  # for this token and is the only policy the token needs.
  #
  # No `sys/` path at all, and one AppRole path, narrowed to `fleet-host-*`, so
  # the token cannot reach the workstation or agent roles. Since S05 of mission
  # openbao-secret-delivery the service authors no policy: every fleet host role
  # carries the one fixed `fleet-host` policy below (`fleetHostPolicy`), which
  # `openbao-hosts converge` loads, and `allowed_parameters` pins the role's
  # `token_policies` to exactly that value. Before, the token could write
  # `sys/policies/acl/fleet-policy-*` and attach any policy to a `fleet-host-*`
  # role, so it could read any KV path through a role it created (both routes
  # were proved against dev-mode OpenBao; scripts/test-bao-fleet.sh keeps the
  # proof). This is the management token's own grant; no host token carries it.
  fleetProvisionServicePolicy = ''
    # Loaded by `openbao-fleet-token` from the root escrow, or by hand:
    #   bao policy write fleet-provision-service ${configDir}/policies/fleet-provision-service.hcl
    # Then re-mint the management token so it carries this policy:
    #   openbao-fleet-token
    # The three `sudo` paths are the ones the OpenBao ACL model refuses
    # otherwise: enumerating accessors, looking one up, and revoking one by
    # accessor are root-ish operations (`sudo` bypasses the path's own permission
    # requirements), so a plain `list`/`update` grant is not enough on its own —
    # which is exactly how the hand-made `fleet-run` fell short.
    path "auth/token/accessors" {
      capabilities = ["sudo", "list", "update"]
    }

    path "auth/token/lookup-accessor" {
      capabilities = ["sudo", "update"]
    }

    path "auth/token/revoke-accessor" {
      capabilities = ["sudo", "update"]
    }

    # The AppRoles the service creates for a host, and every endpoint under them
    # (`/role-id`, `/secret-id`, `/secret-id-accessor/destroy`). Narrowed to the
    # provisioner's own `fleet-host-` prefix (`HostRolePrefix` and
    # `roleNamePattern` in ops/provision/internal/domain/identity.go): the
    # trailing `*` is a prefix match, so one rule covers writing, reading,
    # deleting, reading the RoleID of, and minting a SecretID for
    # `fleet-host-<id>`, and nothing else. A bare `auth/approle/role/*` would also
    # reach the workstation roles (`host-devbox`, `host-homelab`, `host-macbook`,
    # openbao-hosts.sh) and the agent roles (`pi-*`, openbao-agents.sh). The
    # service never LISTs `auth/approle/role` itself, so there is no grant on the
    # directory.
    #
    # `allowed_parameters` is what keeps a role the service writes from reading
    # anything but its own tree. OpenBao refuses (403) a request that carries a
    # key not listed here, or a listed key whose value is not one of the listed
    # values; an empty list admits any value. It compares the value as a whole:
    #   - `token_policies` admits only the string "fleet-host". A JSON list, a
    #     comma-joined "fleet-host,host-homelab", or any other policy is refused,
    #     so the provisioner sends the single string (identity.go, RoleWriteBody).
    #   - `policies`, the deprecated alias of `token_policies`, is not listed, so
    #     it is refused rather than a way round the pin.
    #   - `token_no_default_policy` and `bind_secret_id` admit only `true`: no
    #     `default` policy, and no login without a SecretID.
    #   - nothing else that widens a role is listed: no `token_type`,
    #     `token_period`, `token_bound_cidrs`, `secret_id_bound_cidrs`, `role_id`
    #     (a custom RoleID), `secret_id` (a custom SecretID), `metadata` or
    #     `cidr_list`. One rule covers the whole subtree, so the same list also
    #     governs `/secret-id` (minting takes an empty body; SecretID `metadata`
    #     is refused, and it could not set `role_name` anyway, which AppRole
    #     stamps last), `/role-id` (a read; writing a RoleID needs `role_id`) and
    #     `/policies` (the per-field endpoint, held to the same pin).
    #   - `secret_id_accessor` is listed for `/secret-id-accessor/destroy`.
    # The lifetimes stay open: they shorten or lengthen a token, they never
    # widen what it reads.
    path "auth/approle/role/fleet-host-*" {
      capabilities = ["create", "read", "update", "delete", "list"]
      allowed_parameters = {
        "token_policies"          = ["fleet-host"]
        "token_no_default_policy" = [true]
        "bind_secret_id"          = [true]
        "token_ttl"               = []
        "token_max_ttl"           = []
        "token_explicit_max_ttl"  = []
        "secret_id_ttl"           = []
        "secret_id_num_uses"      = []
        "secret_id_accessor"      = []
      }
    }

    # The service's own data: the tailnet OAuth reference and the per-role
    # ownership claim it writes when it creates an AppRole.
    path "secret/data/fleet/*" {
      capabilities = ["read"]
    }

    path "secret/metadata/fleet/*" {
      capabilities = ["read", "list"]
    }

    # The claim is written, read, and deleted by the service, so it overrides the
    # read-only rule above: OpenBao matches the longest path, and this one is
    # longer.
    path "secret/data/fleet/identity/roles/*" {
      capabilities = ["create", "read", "update", "delete"]
    }

    # Host canaries and enrollment material, written when a host is created and
    # removed with the identity when it is torn down. A host's tree is
    # `hosts/<role name>/` (`fleet-host-<id>`), the segment the `fleet-host`
    # policy's template resolves to, so this one prefix covers every host.
    path "secret/data/hosts/*" {
      capabilities = ["create", "read", "update", "delete", "list"]
    }

    path "secret/metadata/hosts/*" {
      capabilities = ["read", "list", "delete"]
    }
  '';

  # The whole policy set the service's management token carries, in one list, so
  # the set is reviewable in git next to the policy it names. One entry, because
  # the document above is the whole grant: adding a policy here and re-running
  # `openbao-fleet-token` is the whole rotation, because an issued token's policies
  # cannot be edited after creation — a changed set means a new token, which is why
  # the set is data and the token is derived from it.
  fleetProvisionTokenPolicies = [
    "fleet-provision-service"
  ];

  # The agents that own a secret, and therefore get an AppRole identity. One
  # list, because the policy document and the role are generated from the same
  # name: an entry here renders `~/.config/openbao/policies/agent-<name>.hcl`,
  # and `openbao-agents provision` loads that file and turns it into a role with
  # a 15 minute token. `pi-browserbase` is the S05 consumer; the other three are
  # the agent secrets that already exist in secrets/homelab.yaml.
  agents = [
    "pi-browserbase"
    "pi-stt-worker"
    "pi-telegram"
    "pi-whatsapp"
  ];

  # Least privilege, and the whole point of the AppRole: this identity reads its
  # own KV v2 entry and nothing else. Not a list, not a write, not another
  # agent's data — which is why the mission's 403 test (one agent's token
  # reading another agent's path) has a real answer rather than a 404.
  agentPolicy = agent: ''
    # Rendered by nix/services/openbao.nix, one file per entry in the `agents`
    # list there, and loaded into the cluster by `openbao-agents provision`.
    # The flake owns the document; the cluster is given a copy of it.
    #
    # One path of data and one path of metadata, both this agent's own. `read`
    # and nothing else: no create/update/delete, no `list`, and no path outside
    # `secret/`.
    path "secret/data/${agent}" {
      capabilities = ["read"]
    }

    # Version numbers and timestamps, which is how a consumer can tell a rotated
    # value from a stale one. It is not the data of any path, its own included.
    path "secret/metadata/${agent}" {
      capabilities = ["read"]
    }
  '';

  # The workstations that log in to OpenBao as themselves, one AppRole each
  # (mission openbao-secret-delivery, S02). An entry renders
  # `~/.config/openbao/policies/host-<name>.hcl` from openbao-host-policy.hcl,
  # and `openbao-hosts converge` turns it into the role `host-<name>`: a 15
  # minute token, a SecretID with no expiry, both bound to the host's tailnet
  # /32. The credential lives in that host's own sops file as
  # `openbao-approle.json` (`just bao-rotate HOST`). Fleet hosts are not here:
  # they keep the AppRole the provisioner creates (`fleet-host-<id>`), bound to
  # the fixed `fleetHostPolicy` below.
  # scripts/test-sops-secrets.py reads this list.
  hosts = [
    "devbox"
    "homelab"
    "macbook"
  ];

  # Shared KV paths a host may read beyond its own tree, as data: host name ->
  # paths under `secret/` (KV v2 logical paths, no `*`). The template stays one
  # text for every host, and each grant here is an exact path, read only, plus
  # its metadata. Kept in JSON so scripts/test-bao-hosts.sh loads the same grants
  # the cluster gets. S03 gave the lab the Open Gateway key (Pi's wrapper reads
  # it through bao-exec); S05 extends it to the devbox, the Mac and, under the
  # key "fleet-host", the fixed policy every fleet host carries.
  hostSharedReads = builtins.fromJSON (builtins.readFile ./openbao-host-shared.json);

  sharedReadRules =
    host:
    lib.concatMapStrings (
      path:
      # An exact KV path: no glob, no `..`, nothing that widens the grant.
      assert lib.assertMsg (
        builtins.match "[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*" path != null
        && !lib.hasInfix ".." path
      ) "openbao-host-shared.json: '${path}' for ${host} is not an exact KV path";
      ''

      # Shared path, granted to this host in nix/services/openbao-host-shared.json.
      path "secret/data/${path}" {
        capabilities = ["read"]
      }
      path "secret/metadata/${path}" {
        capabilities = ["read"]
      }
    ''
    ) (hostSharedReads.${host} or [ ]);

  hostPolicy =
    host:
    builtins.replaceStrings [ "@HOST@" ] [ host ] (builtins.readFile ./openbao-host-policy.hcl)
    + sharedReadRules host;

  # The one policy every fleet host role carries (S05). Its own tree comes from
  # ACL templating on the AppRole role name; `@APPROLE_ACCESSOR@` stays in the
  # rendered file because the mount accessor exists only on the cluster, and
  # `openbao-hosts converge` substitutes it when it loads the policy. The
  # provisioning service attaches this name and cannot write any policy.
  # ops/provision's fleet_host_policy_test.go reads the template and the
  # "fleet-host" entry of the JSON above.
  fleetHostPolicy = builtins.readFile ./openbao-fleet-host-policy.hcl + sharedReadRules "fleet-host";

  # `writeShellApplication` renders the script body into a store path with a
  # shebang, `set -euo pipefail`, and a PATH built from runtimeInputs, so the
  # unit does not have to trust whatever `age` or `bao` the profile carries.
  # The unseal oneshot's body, rendered the same way. Its runtime inputs are the
  # three tools it is allowed to touch: `bao` for the sealed-state guard, `jq` to
  # cut the threshold worth of shares out of the escrow, and `curl` to post them
  # with the body on stdin.
  unsealScript = pkgs.writeShellApplication {
    name = "openbao-unseal";
    runtimeInputs = with pkgs; [
      openbao
      curl
      jq
      coreutils
    ];
    text = builtins.readFile ./openbao-unseal.sh;
  };

  # The one unseal invocation, shared by the server's ExecStartPost and the boot
  # oneshot so the two cannot drift: the same store path, the same three
  # variables. The escrow reaches the script as a *path* and the address is not
  # a secret; no share, threshold included, and no token is ever an environment
  # value. BAO_ADDR is the local listener: the script sends no X-Forwarded-For,
  # so the forwarded one would answer 400.
  #
  # `unsealWait` bounds the listener wait (seconds). Each request after it has
  # its own 5 s timeout, so a run that never sees a server ends in about a
  # minute at worst; `serverStartTimeout` is the server unit's TimeoutStartSec
  # and leaves headroom above that, because an ExecStartPost that outlives it
  # fails the start (the `-` forgives an exit code, not a timeout).
  # scripts/test-openbao-listeners.py and scripts/test-openbao-unseal.sh read
  # both.
  unsealWait = 30;
  serverStartTimeout = 90;
  unsealEnv = [
    "BAO_ADDR=${localUrl}"
    "OPENBAO_INIT_FILE=%h/.config/sops-nix/secrets/openbao-init.json"
    "OPENBAO_UNSEAL_WAIT=${toString unsealWait}"
  ];
  unsealCommand = "/bin/bash ${unsealScript}/bin/openbao-unseal";

  snapshotScript = pkgs.writeShellApplication {
    name = "openbao-snapshot";
    runtimeInputs = with pkgs; [
      openbao
      age
      coreutils
      gnugrep
      findutils
    ];
    text = builtins.readFile ./openbao-snapshot.sh;
  };

  # Mints the service's management token from the root escrow and writes it to
  # the 0600 file the API and the worker read, with the policy list above baked
  # in at build time. The alternative — an operator typing `bao token create` —
  # is how the token set drifted from the repo in the first place.
  fleetTokenScript = pkgs.writeShellApplication {
    name = "openbao-fleet-token";
    runtimeInputs = with pkgs; [
      openbao
      jq
      coreutils
    ];
    text = builtins.replaceStrings
      [ "@POLICIES@" ]
      [ (lib.concatStringsSep " " fleetProvisionTokenPolicies) ]
      (builtins.readFile ./openbao-fleet-token.sh);
  };

  # The KV mount and the per-agent AppRole identities: one operator command, so
  # the cluster state is a script an operator runs rather than a set of `bao`
  # lines pasted into a runbook. It reads the policy files below, so the
  # documents it loads are the ones reviewed in git; `sops` is a runtime input
  # because `seed` reads the agent secrets through `sops exec-env`.
  agentsScript = pkgs.writeShellApplication {
    name = "openbao-agents";
    runtimeInputs = with pkgs; [
      openbao
      sops
      curl
      jq
      python3
      coreutils
    ];
    text = builtins.readFile ./openbao-agents.sh;
  };

  # The per-host AppRoles: converge, mint, prune, status. Like openbao-agents
  # it reads the policy files the flake renders, so the host set is the `hosts`
  # list above. No tailscale in runtimeInputs: the lab's own /usr/bin/tailscale
  # resolves the /32 (a profile CLI against the apt daemon is the mismatch the
  # serve unit avoids).
  hostsScript = pkgs.writeShellApplication {
    name = "openbao-hosts";
    # sops and python3 for `seed` (S04): the env keys of the lab's sops file are
    # read through `sops exec-file` and parsed into KV fields.
    runtimeInputs = with pkgs; [
      openbao
      jq
      coreutils
      gnugrep
      gnused
      sops
      python3
    ];
    text = builtins.readFile ./openbao-hosts.sh;
  };

  # `tailscale serve` for the forwarded listener. The mapping reaches the script
  # through the unit's Environment, not baked into it, so the published port and
  # backend are readable at evaluation time and the offline test can check that
  # Serve targets the one listener that trusts X-Forwarded-For.
  #
  # The CLI that talks to the daemon it ships with: the lab's tailscaled comes
  # from apt with /usr/bin/tailscale beside it, and the profile's copy is only
  # the fallback (the fleet layer's rule — a newer CLI against an older daemon is
  # how a Serve call fails for no visible reason). `tailscale wait` first,
  # because a user unit can start before tailscaled has reconnected, and a
  # oneshot that failed in that window stays failed.
  serveScript = pkgs.writeShellScript "openbao-serve" ''
    set -eu
    cli=/usr/bin/tailscale
    [ -x "$cli" ] || cli=${pkgs.tailscale}/bin/tailscale
    case "''${1:-}" in
      start)
        "$cli" wait
        exec "$cli" serve --bg --https="$OPENBAO_SERVE_PORT" "$OPENBAO_SERVE_TARGET"
        ;;
      stop)
        exec "$cli" serve --https="$OPENBAO_SERVE_PORT" off
        ;;
      *)
        echo "usage: openbao-serve start|stop" >&2
        exit 2
        ;;
    esac
  '';
in
{
  # `bao` on PATH is what makes the operator commands in the runbook — and the
  # mission's own check, `ssh homelab 'systemctl --user is-active openbao && bao
  # status'` — resolve over a non-interactive ssh command.
  home.packages = [
    pkgs.openbao
    # The tool that reads a snapshot back, and the only thing that can: without
    # an identity age refuses, which is the property the runbook proves.
    pkgs.age
    snapshotScript
    # In PATH so the recovery path in the runbook is a command a human can type
    # ("systemctl --user restart openbao-unseal.service" is the other one). It
    # reads the same 0400 escrow the login user can already read, so it hands out
    # no capability that user did not have.
    unsealScript
    # The operator half of the KV/AppRole layout (docs/secrets.md, "The KV mount
    # and the AppRoles"). It needs the root token, which is the escrow the login
    # user can already read, and the agent secrets, which come through
    # `sops exec-env` on this host.
    agentsScript
    # The per-host AppRoles (docs/secrets.md, "One access file per host"). The
    # root token comes from the same escrow; a SecretID goes to a file or a
    # pipe, never to a terminal.
    hostsScript
    # The management token the fleet provisioning service reads. It needs the
    # root token for the length of one `bao token create`, which the login user
    # can already read, and it writes a token — never prints one.
    fleetTokenScript
  ];

  xdg.configFile = {
    # `text`, so the rendered config is readable at evaluation time
    # (scripts/test-openbao-listeners.py asserts on it without a build).
    "openbao/openbao.hcl".text = configText;
    "openbao/policies/periodic-snapshot.hcl".text = snapshotPolicy;
    # Declared, reviewed, and loaded from here; `openbao-fleet-token` reads the
    # same list the cluster is given.
    "openbao/policies/fleet-provision-service.hcl".text = fleetProvisionServicePolicy;
  }
  // lib.listToAttrs (
    map (agent: {
      name = "openbao/policies/agent-${agent}.hcl";
      value.text = agentPolicy agent;
    }) agents
  )
  // lib.listToAttrs (
    map (host: {
      name = "openbao/policies/host-${host}.hcl";
      value.text = hostPolicy host;
    }) hosts
  )
  // {
    # Not `host-*.hcl`: openbao-hosts reads that glob as its workstation list.
    "openbao/policies/fleet-host.hcl".text = fleetHostPolicy;
  };

  # Every `bao` command on this host talks to the local server. Home Manager
  # writes this into hm-session-vars.sh, which ~/.zshenv sources for shells that
  # never read ~/.zprofile — including the one sshd starts for `ssh homelab
  # 'bao status'`.
  home.sessionVariables.BAO_ADDR = localUrl;

  # Two secrets this module reads, both declared in
  # nix/modules/control-plane/default.nix at mode 0400:
  #   openbao-init.json         `bao operator init` output: five unseal shares,
  #                             threshold 3, and the root token. Escrowed the
  #                             minute it was produced. Read by
  #                             `openbao-unseal.service` below, by path only, and
  #                             never from argv or an environment variable.
  #   openbao-snapshot-token    the periodic, snapshot-only token the timer uses.

  systemd.user.services.openbao = {
    Unit = {
      Description = "OpenBao server with integrated raft storage";
      After = [ "network-online.target" ];
      Wants = [ "network-online.target" ];
      # A config change has to reach the running server. Home Manager restarts
      # only a unit whose *unit file* changed, and the HCL is a separate file, so
      # without a trigger the stanzas above would sit unapplied until the next
      # restart. SIGHUP is the reload OpenBao documents for exactly this
      # (listeners and audit devices); unlike a restart it does not re-seal the
      # node.
      # The trigger is the store file Home Manager renders from `configText`, so
      # a change to any stanza actually reaches the running process.
      X-Reload-Triggers = [ config.xdg.configFile."openbao/openbao.hcl".source ];
    };
    Service = {
      Type = "simple";
      # OpenBao creates the files it owns, never their directories.
      ExecStartPre = "/bin/mkdir -p ${dataDir}/raft ${stateDir}/snapshots";
      # The store path rather than `bao` from the profile: the unit then runs the
      # binary of the generation it was built with, even if the profile symlink
      # is flipped by a later switch before the service restarts.
      ExecStart = "${pkgs.openbao}/bin/bao server -config=${configDir}/openbao.hcl";
      # The reload half of X-Reload-Triggers above.
      ExecReload = "${pkgs.coreutils}/bin/kill -HUP $MAINPID";
      # Unseal on every start, not only at boot (S06). The boot oneshot below
      # runs once per boot and then stays "active", so before this a
      # `systemctl --user stop/start openbao`, or a `Restart=always` after a
      # crash, left the node sealed and every bao-exec consumer failing 70 until
      # a human ran the unseal. `env` gives the script its three variables
      # without putting them in the server's own environment, and the leading
      # `-` means an unseal failure (no escrow yet at boot, a listener that
      # never answered) never fails the server: the oneshot, or a human, is
      # still there to finish the job.
      ExecStartPost = "-${pkgs.coreutils}/bin/env ${lib.concatStringsSep " " unsealEnv} ${unsealCommand}";
      # Covers ExecStartPre, the server's bind and the ExecStartPost above,
      # whose worst case is about a minute (see `unsealWait`).
      TimeoutStartSec = serverStartTimeout;
      Restart = "always";
      RestartSec = "5";
      # No sops dependency on purpose: a server that cannot unseal itself needs
      # neither a share nor a token to run. With the escrow missing the
      # ExecStartPost exits 1 at once, and the `-` swallows it.
      Environment = [ "PATH=${unitPath}" ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };

  # Publishes the forwarded listener as https://<homelab tailnet name>:8200.
  # `--bg` stores the mapping in tailscaled and replaces whatever that port had,
  # so a restart re-asserts the same state rather than appending; stop turns off
  # this one port and leaves any other Serve mapping on the host alone.
  #
  # Prerequisites, each a one-time owner action (the lab user has no sudo):
  #   - the tailnet has MagicDNS and HTTPS certificates enabled (admin console,
  #     DNS page), or Serve cannot obtain the tailnet certificate;
  #   - `sudo tailscale set --operator=$USER` on the lab, so this user unit may
  #     configure Serve at all. Without it the unit fails and logs why, which
  #     is the honest state: OpenBao is up on loopback and simply unpublished.
  # The tailnet policy, not this unit, decides who reaches the port (the grant
  # is drafted in the mission artifact for S01).
  #
  # Not `PartOf=openbao.service`: a server restart must not unpublish the port,
  # and a mapping whose backend is briefly down is the less surprising state.
  systemd.user.services.openbao-serve = {
    Unit = {
      Description = "Publish OpenBao on the tailnet through Tailscale Serve";
      After = [
        "network-online.target"
        "openbao.service"
      ];
      Wants = [ "network-online.target" ];
    };
    Service = {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "/bin/bash ${serveScript} start";
      # The leading `-` keeps a stop from failing when tailscaled is gone.
      ExecStop = "-/bin/bash ${serveScript} stop";
      Restart = "on-failure";
      RestartSec = 5;
      Environment = [
        "PATH=${unitPath}"
        "OPENBAO_SERVE_PORT=${toString servePort}"
        "OPENBAO_SERVE_TARGET=http://${forwardedAddr}"
      ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };

  # The unseal chain. Unattended custody is the human's recorded decision for
  # this mission (docs/secrets.md, "Unattended unseal"): a lab reboot ends with a
  # serving node and nobody at a terminal.
  #
  # Ordering alone is not the mechanism, and believing it was is the bug this
  # unit carried until S03's review: `After=` only *orders* two units, it does
  # not *pull* one in. If nothing else in the transaction happens to want
  # sops-nix.service, the escrow was never published and this unit failed after
  # a boot — the node stayed sealed. So every dependency below is named twice:
  # `Wants=` puts the unit in the same transaction, `After=` orders it before
  # this one. Starting this unit alone is then enough to bring the whole chain
  # up, which is what the cold-start proof exercises.
  #
  # `Wants`, not `Requires`: a sops-nix failure must not cancel the unseal. The
  # script already refuses loudly when the escrow is unreadable (exit 1, "the key
  # openbao-init.json is missing from sops"), so a broken sops shows up as a red
  # unseal unit either way, and `Requires` would only hide the reason. The script
  # also waits for the listener and skips an already-unsealed node, so a
  # start-order race degrades to a no-op rather than a failure.
  #
  # `RemainAfterExit = "yes"` keeps the unit green after it has done its job (the
  # oneshot exits once the node is unsealed, and an inactive unit after boot would
  # read as "the unseal did not happen"). The cost is that `start` is a no-op once
  # it has run, which is why the server also runs the same command as its
  # ExecStartPost (S06): a server restart unseals itself. A node re-sealed by
  # hand (`bao operator seal`) with the server still running is restored with
  # `systemctl --user restart openbao-unseal.service` — the idempotent guard makes
  # that safe when the node is already unsealed.
  #
  # The two paths do not race at boot: `After=openbao.service` orders this unit
  # after the server's ExecStartPost has returned (a Type=simple unit is not
  # "started" until then), so this oneshot sees the result and is a no-op, or
  # unseals when the ExecStartPost found no escrow yet. A concurrent run by hand
  # is safe too (openbao-unseal.sh, "Idempotent on purpose").
  systemd.user.services.openbao-unseal = {
    Unit = {
      Description = "Unseal OpenBao from the sops-deployed init escrow";
      After = [
        "sops-nix.service"
        "openbao.service"
      ];
      # See the comment above: the escrow comes from sops-nix.service and the
      # socket from openbao.service, so this oneshot pulls both rather than
      # trusting that `default.target` dragged them into the same transaction.
      Wants = [
        "sops-nix.service"
        "openbao.service"
      ];
    };
    Service = {
      Type = "oneshot";
      RemainAfterExit = "yes";
      ExecStart = unsealCommand;
      # The same three variables as the server's ExecStartPost (`unsealEnv`).
      Environment = [ "PATH=${unitPath}" ] ++ unsealEnv;
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };

  systemd.user.services.openbao-snapshot = {
    Unit = {
      Description = "Age-encrypt a raft snapshot of OpenBao";
      # The token arrives through sops-nix's oneshot. The server has to be up and
      # unsealed or there is nothing to save; the script says so and exits 0
      # rather than failing the timer, because a sealed server is a legal state
      # (S02 ends there) and a red unit every night would hide a real failure.
      After = [
        "sops-nix.service"
        "openbao.service"
      ];
      Wants = [ "sops-nix.service" ];
    };
    Service = {
      Type = "oneshot";
      # `/bin/bash` is explicit so the unit names its interpreter (the 203/EXEC
      # class); the script itself is a store path from the same generation.
      ExecStart = "/bin/bash ${snapshotScript}/bin/openbao-snapshot --recipient ${adminRecipient}";
      Environment = [
        "PATH=${unitPath}"
        "BAO_ADDR=${localUrl}"
        # The token is a periodic, snapshot-only token, not an unseal share: it
        # can read sys/storage/raft/snapshot and nothing else. It reaches the
        # script as a file path, so it never appears in the unit's argv.
        "BAO_TOKEN_FILE=%h/.config/sops-nix/secrets/openbao-snapshot-token"
      ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    # The timer pulls it. `linked` is its steady state, same as the
    # semianalysis pair in nix/services/homelab.nix.
    Install.WantedBy = [ ];
  };

  systemd.user.timers.openbao-snapshot = {
    Unit.Description = "Snapshot OpenBao once a day";
    Timer = {
      OnCalendar = "*-*-* 04:15:00";
      # A missed run happens at the next boot/login instead of silently skipping
      # a day, which matters because the lab is not always on.
      Persistent = true;
      RandomizedDelaySec = 600;
      Unit = "openbao-snapshot.service";
    };
    Install.WantedBy = [ "timers.target" ];
  };
}
