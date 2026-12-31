{
  lib,
  craneLib,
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
  mold,
}:
let
  runtimeLibs = lib.makeLibraryPath [
    libGL
    vulkan-loader
    wayland
    libxkbcommon
    libxcb
  ];

  # Only Cargo.toml and Cargo.lock invalidate the compiled dependency cache.
  depsSrc = lib.fileset.toSource {
    root = ../linux/atlas;
    fileset = lib.fileset.unions [
      ../linux/atlas/Cargo.toml
      ../linux/atlas/Cargo.lock
    ];
  };

  fullSrc = lib.fileset.toSource {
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

  commonArgs = {
    pname = "proxy-router-atlas";
    version = (lib.importTOML ../linux/atlas/Cargo.toml).package.version;
    strictDeps = true;
    cargoToml = ../linux/atlas/Cargo.toml;
    cargoLock = ../linux/atlas/Cargo.lock;
    cargoVendorDir = craneLib.vendorCargoDeps { cargoLock = ../linux/atlas/Cargo.lock; };

    nativeBuildInputs = [
      pkg-config
      mold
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

    RUSTFLAGS = "-C link-arg=-fuse-ld=mold";
  };

  cargoArtifacts = craneLib.buildDepsOnly (
    commonArgs
    // {
      src = depsSrc;
    }
  );

  packageArgs = commonArgs // {
    inherit cargoArtifacts;
    src = fullSrc;
    sourceRoot = "source/linux/atlas";
  };
in
craneLib.buildPackage (
  packageArgs
  // {
    # Tests run in flake checks so nixos-rebuild does not compile a second test binary.
    doCheck = false;

    # The Go client embeds the ELF itself. RPATH also applies to the dependencies
    # of drivers loaded at runtime, including native drivers on non-NixOS hosts.
    postFixup = ''
      patchelf --force-rpath --add-rpath \
        "${runtimeLibs}:/run/opengl-driver/lib:/usr/lib/${stdenv.hostPlatform.parsed.cpu.name}-linux-gnu:/usr/lib64:/usr/lib" \
        "$out/bin/proxy-router-atlas"
    '';

    passthru = {
      inherit cargoArtifacts;
      tests = craneLib.cargoTest packageArgs;
    };

    meta.mainProgram = "proxy-router-atlas";
  }
)
