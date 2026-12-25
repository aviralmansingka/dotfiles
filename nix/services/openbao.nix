{
  config,
  lib,
  pkgs,
  ...
}:

let
  home = config.home.homeDirectory;
  configDir = "${config.xdg.configHome}/openbao";
  dataDir = "${home}/.local/share/openbao";
  stateDir = "${home}/.local/state/openbao";

  localAddr = "127.0.0.1:8200";
  localClusterAddr = "127.0.0.1:8201";
  forwardedAddr = "127.0.0.1:8210";
  forwardedClusterAddr = "127.0.0.1:8211";
  localUrl = "http://${localAddr}";

  servePort = 8200;

  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";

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

  snapshotPolicy = ''
    # Loaded once, by the operator, right after init:
    #   bao policy write openbao-periodic-snapshot ${configDir}/policies/periodic-snapshot.hcl
    # It backs the periodic token that secrets/homelab.yaml holds as
    # `openbao-snapshot-token` (docs/secrets.md, "Runbook 5 — OpenBao on the lab").
    path "sys/storage/raft/snapshot" {
      capabilities = ["read"]
    }
  '';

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

    path "secret/metadata/fleet/identity/roles/*" {
      capabilities = ["read", "list", "delete"]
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

  fleetProvisionTokenPolicies = [
    "fleet-provision-service"
  ];

  agents = [
    "pi-browserbase"
    "pi-stt-worker"
    "pi-telegram"
    "pi-whatsapp"
  ];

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

  hosts = [
    "devbox"
    "homelab"
    "macbook"
  ];

  hostSharedReads = builtins.fromJSON (builtins.readFile ./openbao-host-shared.json);

  sharedReadRules =
    host:
    lib.concatMapStrings (
      path:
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

  # "fleet-host" entry of the JSON above.
  fleetHostPolicy = builtins.readFile ./openbao-fleet-host-policy.hcl + sharedReadRules "fleet-host";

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

  hostsScript = pkgs.writeShellApplication {
    name = "openbao-hosts";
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
  home.packages = [
    pkgs.openbao
    pkgs.age
    snapshotScript
    unsealScript
    agentsScript
    hostsScript
    fleetTokenScript
  ];

  xdg.configFile = {
    "openbao/openbao.hcl".text = configText;
    "openbao/policies/periodic-snapshot.hcl".text = snapshotPolicy;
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
    "openbao/policies/host-homelab-google.hcl".text = ''
      path "secret/data/google-workspace" {
        capabilities = ["read"]
      }

      path "secret/metadata/google-workspace" {
        capabilities = ["read"]
      }
    '';
    "openbao/policies/fleet-host.hcl".text = fleetHostPolicy;
  };

  home.sessionVariables = {
    BAO_ADDR = localUrl;
    OPENBAO_TAILNET_NAME_HOMELAB_GOOGLE = "homelab";
    OPENBAO_TAILNET_NAME_MACBOOK = "avirals-macbook-pro";
  };

  systemd.user.services.openbao = {
    Unit = {
      Description = "OpenBao server with integrated raft storage";
      After = [ "network-online.target" ];
      Wants = [ "network-online.target" ];
      X-Reload-Triggers = [ config.xdg.configFile."openbao/openbao.hcl".source ];
    };
    Service = {
      Type = "simple";
      ExecStartPre = "/bin/mkdir -p ${dataDir}/raft ${stateDir}/snapshots";
      ExecStart = "${pkgs.openbao}/bin/bao server -config=${configDir}/openbao.hcl";
      ExecReload = "${pkgs.coreutils}/bin/kill -HUP $MAINPID";
      ExecStartPost = "-${pkgs.coreutils}/bin/env ${lib.concatStringsSep " " unsealEnv} ${unsealCommand}";
      TimeoutStartSec = serverStartTimeout;
      Restart = "always";
      RestartSec = "5";
      Environment = [ "PATH=${unitPath}" ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };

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

  # "started" until then), so this oneshot sees the result and is a no-op, or
  systemd.user.services.openbao-unseal = {
    Unit = {
      Description = "Unseal OpenBao from the sops-deployed init escrow";
      After = [
        "sops-nix.service"
        "openbao.service"
      ];
      Wants = [
        "sops-nix.service"
        "openbao.service"
      ];
    };
    Service = {
      Type = "oneshot";
      RemainAfterExit = "yes";
      ExecStart = unsealCommand;
      Environment = [ "PATH=${unitPath}" ] ++ unsealEnv;
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };

  systemd.user.services.openbao-snapshot = {
    Unit = {
      Description = "Age-encrypt a raft snapshot of OpenBao";
      After = [
        "sops-nix.service"
        "openbao.service"
      ];
      Wants = [ "sops-nix.service" ];
    };
    Service = {
      Type = "oneshot";
      ExecStart = "/bin/bash ${snapshotScript}/bin/openbao-snapshot --recipient ${adminRecipient}";
      Environment = [
        "PATH=${unitPath}"
        "BAO_ADDR=${localUrl}"
        "BAO_TOKEN_FILE=%h/.config/sops-nix/secrets/openbao-snapshot-token"
      ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ ];
  };

  systemd.user.timers.openbao-snapshot = {
    Unit.Description = "Snapshot OpenBao once a day";
    Timer = {
      OnCalendar = "*-*-* 04:15:00";
      Persistent = true;
      RandomizedDelaySec = 600;
      Unit = "openbao-snapshot.service";
    };
    Install.WantedBy = [ "timers.target" ];
  };
}
