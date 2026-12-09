{ lib, ... }:

{
  home.username = lib.mkDefault "ubuntu";
  home.homeDirectory = lib.mkDefault "/home/ubuntu";

}
