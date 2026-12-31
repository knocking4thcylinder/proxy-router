{
  description = "Go proxy-router with the embedded Atlas panel";
  nixConfig = {
    extra-substituters = [ "https://k4c.cachix.org" ];
    extra-trusted-public-keys = [
      "k4c.cachix.org-1:I4wmxAhYUMniuOrKl/jQhjPl5i6xFRj5I+DVAWgHKlg="
    ];
  };
  inputs = {
    nixpkgs.url = "https://channels.nixos.org/nixpkgs-unstable/nixexprs.tar.zst";
    crane.url = "github:ipetkov/crane";
  };
  outputs =
    {
      self,
      nixpkgs,
      crane,
    }:
    let
      systems = nixpkgs.lib.genAttrs [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
    in
    {
      packages = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          craneLib = crane.mkLib pkgs;
          linuxAtlas = pkgs.callPackage ./nix/atlas.nix { inherit craneLib; };
          proxyRouter = pkgs.callPackage ./nix/proxy-router.nix (
            if pkgs.stdenv.hostPlatform.isLinux then
              { atlas = linuxAtlas; }
            else
              {
                inherit (pkgs) swift apple-sdk_15;
              }
          );
        in
        {
          proxy-router = proxyRouter;
          default = proxyRouter;
        }
        // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          atlas = linuxAtlas;
        }
      );

      apps = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = {
            type = "app";
            meta.description = "Start the Atlas tray or run a proxy-router command";
            program = toString (
              pkgs.writeShellScript "proxy-router" ''
                if [ "$#" -eq 0 ]; then set -- tray; fi
                exec ${nixpkgs.lib.getExe self.packages.${system}.proxy-router} "$@"
              ''
            );
          };
        }
      );

      checks = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          inherit (self.packages.${system}) proxy-router;
        }
        // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
          atlas-tests = self.packages.${system}.atlas.passthru.tests;
        }
      );
      devShells = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell (
            if pkgs.stdenv.hostPlatform.isLinux then
              {
                inputsFrom = [ self.packages.${system}.atlas ];
                packages = with pkgs; [
                  go
                  gopls
                  rustfmt
                  clippy
                  rust-analyzer
                ];
                LD_LIBRARY_PATH = pkgs.lib.makeLibraryPath [
                  pkgs.libGL
                  pkgs.vulkan-loader
                  pkgs.wayland
                ];
              }
            else
              {
                packages = with pkgs; [
                  go
                  gopls
                  swift
                  apple-sdk_15
                ];
              }
          );
        }
      );
    };
}
