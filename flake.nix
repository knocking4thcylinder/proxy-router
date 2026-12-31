{
  description = "Go proxy-router with the embedded Linux Atlas panel";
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
      ];
    in
    {
      packages = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          craneLib = crane.mkLib pkgs;
        in
        {
          atlas = pkgs.callPackage ./nix/atlas.nix { inherit craneLib; };
          proxy-router = pkgs.callPackage ./nix/proxy-router.nix { inherit (self.packages.${system}) atlas; };
          default = self.packages.${system}.proxy-router;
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

      checks = systems (system: {
        inherit (self.packages.${system}) proxy-router;
        atlas-tests = self.packages.${system}.atlas.passthru.tests;
      });
      devShells = systems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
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
          };
        }
      );
    };
}
