# The workstation layer: a Linux box a person works on. The CUDA toolkit on
# PATH and LD_LIBRARY_PATH, the libvirt client, and the user units from
# nix/services — every one of them shipped as a file with no WantedBy.
#
# Nothing here starts on its own. Which daemons run is the control-plane
# layer's decision (`fleet.controlPlane.piDaemons.enable` in
# ../control-plane), so a workstation that is not the control plane (the
# devbox) carries the unit files and runs none of them.
# scripts/test-nix-layers.sh (`layers`) fails if a unit here gains a WantedBy.
{
  pkgs,
  lib,
  ...
}:

{
  imports = [
    # The user units (the pi-* daemons, the WhatsApp bridge, and the two
    # auto-sync jobs), rendered with an empty WantedBy.
    ../../services
  ];

  home.packages = [
    # The libvirt client side, kept as a capability. The daemon, QEMU and the
    # kernel modules stay with apt; guest definitions are not tracked here.
    pkgs.libvirt
    # Google's Antigravity agent CLI (`agy`). Unfree, prebuilt binary; the
    # flake constructors set config.allowUnfree (nix/lib/fleet.nix). The Mac
    # lists it in ../macbook/home.nix; fleet hosts do not get it.
    pkgs.antigravity-cli
  ];

  # apt owns the CUDA toolkit under /usr/local/cuda, so these are host paths.
  # It goes last in PATH, behind ../linux's toolchain directories. Those are
  # mkAfter (order 1500); a plain mkAfter here would not keep the two apart,
  # because the module system lists a later module's definitions first.
  home.sessionPath = lib.mkOrder 1600 [ "/usr/local/cuda/bin" ];
  home.sessionVariables.CUDA_HOME = "/usr/local/cuda";
  home.sessionSearchVariables.LD_LIBRARY_PATH = [ "/usr/local/cuda/lib64" ];
}
