// build.rs: link against libndpi when the `ndpi` feature is enabled.
//
// We use pkg-config when available; otherwise fall back to default search
// paths (/usr/local/lib + /usr/lib). The user is expected to have run
// `make install` from the nDPI source tree or installed `libndpi-dev`.
fn main() {
    println!("cargo:rerun-if-changed=build.rs");
    println!("cargo:rerun-if-changed=src/ndpi/shim.c");

    #[cfg(feature = "ndpi")]
    {
        // Discover libndpi include dir via pkg-config; fall back to defaults.
        let include_dirs: Vec<String> = std::process::Command::new("pkg-config")
            .args(["--cflags-only-I", "libndpi"])
            .output()
            .ok()
            .and_then(|o| String::from_utf8(o.stdout).ok())
            .map(|s| {
                s.split_whitespace()
                    .filter_map(|t| t.strip_prefix("-I").map(String::from))
                    .collect()
            })
            .unwrap_or_else(|| vec!["/usr/local/include".to_string(), "/usr/include".to_string()]);

        let mut build = cc::Build::new();
        build.file("src/ndpi/shim.c").flag_if_supported("-Wno-unused-parameter");
        for inc in &include_dirs {
            build.include(inc);
        }
        build.compile("netsentry_ndpi_shim");

        // Try pkg-config first.
        let used_pkgcfg = std::process::Command::new("pkg-config")
            .args(["--exists", "libndpi"])
            .status()
            .map(|s| s.success())
            .unwrap_or(false);

        if used_pkgcfg {
            // Extract -L and -l flags from pkg-config.
            if let Ok(out) = std::process::Command::new("pkg-config")
                .args(["--libs", "libndpi"])
                .output()
            {
                let s = String::from_utf8_lossy(&out.stdout);
                for tok in s.split_whitespace() {
                    if let Some(rest) = tok.strip_prefix("-L") {
                        println!("cargo:rustc-link-search=native={rest}");
                    } else if let Some(rest) = tok.strip_prefix("-l") {
                        println!("cargo:rustc-link-lib={rest}");
                    }
                }
            }
        } else {
            // Default: try /usr/local/lib first (where source install lands),
            // then system default.
            println!("cargo:rustc-link-search=native=/usr/local/lib");
            println!("cargo:rustc-link-lib=ndpi");
        }
        // libndpi needs libm + libpthread on Linux.
        println!("cargo:rustc-link-lib=m");
        println!("cargo:rustc-link-lib=pthread");
    }
}
