module github.com/Satya-jit/tofu-flow

// Language level stays on the oldest supported Go line so the module
// builds for the widest supported audience; the toolchain directive
// pins builds to the latest patched release for security fixes.
go 1.26

toolchain go1.27.5
