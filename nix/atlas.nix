{
  lib,
  rustPlatform,
  stdenv,
  pkg-config,
  fontconfig,
  freetype,
  libxkbcommon,
  libxcb,
  libGL,
  vulkan-loader,
  wayland,
  patchelf,
}:
let
  runtimeLibs = lib.makeLibraryPath [
    libGL
    vulkan-loader
    wayland
    libxkbcommon
    libxcb
  ];
in
rustPlatform.buildRustPackage {
  pname = "proxy-router-atlas";
  version = (lib.importTOML ../linux/atlas/Cargo.toml).package.version;
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../linux/atlas/Cargo.toml
      ../linux/atlas/Cargo.lock
      ../linux/atlas/build.rs
      ../linux/atlas/src
      ../internal/cli/flags
      ../internal/cli/icons
      ../internal/cli/tiling-desktops.txt
      ../assets/tray
    ];
  };
  sourceRoot = "source/linux/atlas";
  cargoLock.lockFile = ../linux/atlas/Cargo.lock;
  nativeBuildInputs = [
    pkg-config
    patchelf
  ];
  buildInputs = [
    fontconfig
    freetype
    libxkbcommon
    libxcb
    libGL
    wayland
  ];

  # The Go client embeds the ELF itself. RPATH also applies to the dependencies
  # of drivers loaded at runtime, including native drivers on non-NixOS hosts.
  postFixup = ''
    patchelf --force-rpath --add-rpath \
      "${runtimeLibs}:/run/opengl-driver/lib:/usr/lib/${stdenv.hostPlatform.parsed.cpu.name}-linux-gnu:/usr/lib64:/usr/lib" \
      "$out/bin/proxy-router-atlas"
  '';

  meta.mainProgram = "proxy-router-atlas";
}
