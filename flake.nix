{
  description = "Command-line proxy client with subscriptions and file-based routing (Xray-core)";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
        "x86_64-darwin"
      ];
      forAllSystems = lib.genAttrs systems;

      version =
        if self ? shortRev then
          "0.1.3-unstable-${self.shortRev}"
        else if self ? dirtyShortRev then
          "0.1.3-unstable-${self.dirtyShortRev}"
        else
          "dev";

      mkPackages =
        pkgs:
        let
          base = pkgs.callPackage ./nix/package.nix {
            inherit version;
          };
        in
        {
          proxy-router = base;
          proxy-router-headless = base.override { enableGui = false; };
          proxy-router-nightly = base.override { channel = "nightly"; };
        };
    in
    {
      overlays.default = final: _prev: mkPackages final;

      packages = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          pkgsOut = mkPackages pkgs;
        in
        pkgsOut
        // {
          default = pkgsOut.proxy-router;
        }
      );

      apps = forAllSystems (system: {
        default = {
          type = "app";
          program = lib.getExe self.packages.${system}.proxy-router;
          meta = self.packages.${system}.proxy-router.meta;
        };
      });

      devShells = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          pkg = self.packages.${system}.proxy-router;
          goPkg =
            if lib.versionAtLeast pkgs.go.version "1.27" then
              pkgs.go
            else if pkgs ? go_1_27 then
              pkgs.go_1_27
            else
              throw "proxy-router requires Go >= 1.27";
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
        {
          default = pkgs.mkShell {
            inputsFrom = [ pkg ];
            packages = [
              goPkg
              pkgs.gopls
            ];

            shellHook = lib.optionalString pkgs.stdenv.hostPlatform.isLinux ''
              export LD_LIBRARY_PATH="${lib.makeLibraryPath linuxDevLibs}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
            '';
          };
        }
      );

      checks = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          package = self.packages.${system}.proxy-router;
          headless = self.packages.${system}.proxy-router-headless;
        }
      );
    };
}
