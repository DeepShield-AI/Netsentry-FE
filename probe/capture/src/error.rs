//! Capture 进程统一错误类型。

use std::io;

#[derive(Debug, thiserror::Error)]
pub enum Error {
    #[error("io: {0}")]
    Io(#[from] io::Error),

    #[error("config: {0}")]
    Config(String),

    #[error("toml: {0}")]
    Toml(#[from] toml::de::Error),

    #[error("setsockopt {what}: {source}")]
    SetSockOpt {
        what: &'static str,
        #[source]
        source: io::Error,
    },

    #[error("interface {0:?} not found")]
    IfaceNotFound(String),

    #[error("ipc: {0}")]
    Ipc(String),
}

pub type Result<T> = std::result::Result<T, Error>;
