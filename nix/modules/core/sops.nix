{
  pkgs,
  ...
}:

{
  home.packages = [
    pkgs.sops
    pkgs.ssh-to-age
  ];

  sops.defaultSopsFormat = "yaml";
}
