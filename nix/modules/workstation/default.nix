{
  pkgs,
  lib,
  ...
}:

{
  imports = [
    ../../services
  ];

  home.packages = [
    pkgs.libvirt
  ];

  home.sessionPath = lib.mkOrder 1600 [ "/usr/local/cuda/bin" ];
  home.sessionVariables.CUDA_HOME = "/usr/local/cuda";
  home.sessionSearchVariables.LD_LIBRARY_PATH = [ "/usr/local/cuda/lib64" ];
}
