{
  pkgs ? import <nixpkgs> { },
}:
let
  inherit (pkgs) lib;
  pkg = import ./default.nix { inherit pkgs; };
  x11 = {
    libx11 = pkgs.libx11 or pkgs.xorg.libX11;
    libxcursor = pkgs.libxcursor or pkgs.xorg.libXcursor;
    libxi = pkgs.libxi or pkgs.xorg.libXi;
    libxrandr = pkgs.libxrandr or pkgs.xorg.libXrandr;
    libxinerama = pkgs.libxinerama or pkgs.xorg.libXinerama;
    libxxf86vm = pkgs.libxxf86vm or pkgs.xorg.libXxf86vm;
    libxext = pkgs.libxext or pkgs.xorg.libXext;
    libxrender = pkgs.libxrender or pkgs.xorg.libXrender;
  };
  linuxDevLibs = [
    pkgs.libglvnd
    pkgs.wayland
    pkgs.libxkbcommon
    pkgs.vulkan-loader
    x11.libx11
    x11.libxcursor
    x11.libxi
    x11.libxrandr
    x11.libxinerama
    x11.libxxf86vm
    x11.libxext
    x11.libxrender
  ];
in
pkgs.mkShell {
  inputsFrom = [ pkg ];
  packages = [
    pkgs.gopls
  ];

  shellHook = lib.optionalString pkgs.stdenv.hostPlatform.isLinux ''
    export LD_LIBRARY_PATH="${lib.makeLibraryPath linuxDevLibs}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  '';
}
