# NetSentry Capture — Builder Image
#
# Produces a hermetic build environment with Rust + libndpi + all C deps.
# All mirrors default to China domestic sources (aliyun / rsproxy / TUNA).
#
# Build:
#   bash deploy/builder/build-image.sh
#
# Usage:
#   docker run --rm -v $PWD/probe/capture:/zerotrace netsentry-builder \
#       bash -c "cd /zerotrace && cargo build --release"

FROM ubuntu:22.04

ARG DEBIAN_FRONTEND=noninteractive
ARG RUST_VERSION=1.83.0
ARG NDPI_VERSION=4.12

# ── APT: aliyun mirror ──────────────────────────────────────────────────
RUN sed -i 's|archive.ubuntu.com|mirrors.aliyun.com|g; s|security.ubuntu.com|mirrors.aliyun.com|g' \
        /etc/apt/sources.list

# ── System build deps ────────────────────────────────────────────────────
RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential pkg-config git curl ca-certificates \
        libpcap-dev libtool autoconf automake \
        libssl-dev zlib1g-dev libgcrypt20-dev libpcre2-dev libmaxminddb-dev \
    && rm -rf /var/lib/apt/lists/*

# ── Build & install nDPI from bundled source ─────────────────────────────
COPY ndpi-src/ /tmp/nDPI/
RUN if [ ! -f /tmp/nDPI/autogen.sh ]; then \
        echo "ERROR: Bundled nDPI source not found. Run build-image.sh from repo root." >&2 && exit 1; \
    fi && \
    cd /tmp/nDPI && \
    ./autogen.sh && \
    ./configure --prefix=/usr/local && \
    make -j"$(nproc)" && \
    make install && \
    ldconfig && \
    rm -rf /tmp/nDPI

# Verify nDPI is linkable
RUN pkg-config --modversion libndpi && \
    echo "nDPI $(pkg-config --modversion libndpi) installed OK"

# ── Rust toolchain (rsproxy.cn mirror) ───────────────────────────────────
ENV RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    PATH=/usr/local/cargo/bin:$PATH \
    CARGO_NET_GIT_FETCH_WITH_CLI=true \
    RUSTUP_DIST_SERVER=https://rsproxy.cn \
    RUSTUP_UPDATE_ROOT=https://rsproxy.cn/rustup

RUN curl --proto '=https' --tlsv1.2 -sSf --retry 3 --retry-delay 5 \
        https://rsproxy.cn/rustup-init.sh | \
        sh -s -- -y --default-toolchain ${RUST_VERSION} --profile minimal && \
    rustc --version && cargo --version

# ── Cargo crate mirror (TUNA) ───────────────────────────────────────────
RUN mkdir -p $CARGO_HOME && printf '\
[source.crates-io]\n\
replace-with = "tuna"\n\
\n\
[source.tuna]\n\
registry = "sparse+https://mirrors.tuna.tsinghua.edu.cn/crates.io-index/"\n' \
    > $CARGO_HOME/config.toml

WORKDIR /zerotrace
CMD ["bash"]
