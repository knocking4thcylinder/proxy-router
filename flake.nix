{
  description = "Go proxy-router with the embedded Linux Atlas panel";
  inputs.nixpkgs.url = "https://channels.nixos.org/nixpkgs-unstable/nixexprs.tar.zst";
  outputs =
    { self, nixpkgs }:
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
        in
        {
          atlas = pkgs.callPackage ./nix/atlas.nix { };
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
