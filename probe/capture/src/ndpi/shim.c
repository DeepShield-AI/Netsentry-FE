/*
 * shim.c: thin C glue between Rust and libndpi.
 *
 * We deliberately do NOT mirror the entire `ndpi_flow_struct` (~5 KB,
 * frequently changing across nDPI versions) in Rust. Instead this shim
 * exposes a small, version-stable extraction API.
 *
 * Build: invoked by build.rs via the `cc` crate; only compiled when the
 * `ndpi` cargo feature is enabled.
 */

#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <ctype.h>

#include <ndpi/ndpi_api.h>
#include <ndpi/ndpi_typedefs.h>

/* ─── helpers ─────────────────────────────────────────────────────── */

/* Convert a hex char to 4-bit nibble; returns 0xFF on invalid input. */
static inline uint8_t hex_nibble(char c) {
    if (c >= '0' && c <= '9') return (uint8_t)(c - '0');
    if (c >= 'a' && c <= 'f') return (uint8_t)(c - 'a' + 10);
    if (c >= 'A' && c <= 'F') return (uint8_t)(c - 'A' + 10);
    return 0xFF;
}

/* Convert a 32-char hex string to 16-byte binary MD5.
 * Returns 1 on success, 0 if src is empty/invalid. */
static int hex_to_md5(const char *src, size_t src_len, uint8_t dst[16]) {
    memset(dst, 0, 16);
    if (src_len < 32) return 0;
    /* Check that the first char is printable hex (quick "empty" test) */
    if (!isxdigit((unsigned char)src[0])) return 0;
    for (int i = 0; i < 16; i++) {
        uint8_t hi = hex_nibble(src[i*2]);
        uint8_t lo = hex_nibble(src[i*2+1]);
        if (hi == 0xFF || lo == 0xFF) { memset(dst, 0, 16); return 0; }
        dst[i] = (hi << 4) | lo;
    }
    return 1;
}

/* Copy a NUL-terminated string into a fixed-size buffer, NUL-padding.
 * Returns bytes written (excluding NUL). */
static size_t copy_str(const char *src, char *dst, size_t dst_len) {
    if (!src || !dst || dst_len == 0) return 0;
    size_t n = strlen(src);
    if (n >= dst_len) n = dst_len - 1;
    memcpy(dst, src, n);
    memset(dst + n, 0, dst_len - n);
    return n;
}

/* ─── basic extractors (v1-v4) ────────────────────────────────────── */

uint32_t sg_ndpi_flow_sizeof(void) {
    return ndpi_detection_get_sizeof_ndpi_flow_struct();
}

uint64_t sg_ndpi_flow_risk(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return (uint64_t)flow->risk;
}

size_t sg_ndpi_flow_host(const struct ndpi_flow_struct *flow,
                        char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) return 0;
    const char *src = flow->host_server_name;
    size_t n = strnlen(src, sizeof(flow->host_server_name));
    if (n >= dst_len) n = dst_len - 1;
    memcpy(dst, src, n);
    dst[n] = '\0';
    return n;
}

/* ─── v5 security field extractors ────────────────────────────────── */

/* nDPI confidence enum → u8. */
uint8_t sg_ndpi_flow_confidence(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return (uint8_t)flow->confidence;
}

/* JA3 client fingerprint: 32-char hex → 16-byte binary MD5.
 * Returns 1 on success (wrote 16 bytes), 0 if empty. */
int sg_ndpi_flow_ja3_client(const struct ndpi_flow_struct *flow,
                            uint8_t dst[16]) {
    if (!flow) { memset(dst, 0, 16); return 0; }
    return hex_to_md5(flow->protos.tls_quic.ja3_client,
                      sizeof(flow->protos.tls_quic.ja3_client), dst);
}

/* JA3S server fingerprint: 32-char hex → 16-byte binary MD5. */
int sg_ndpi_flow_ja3_server(const struct ndpi_flow_struct *flow,
                            uint8_t dst[16]) {
    if (!flow) { memset(dst, 0, 16); return 0; }
    return hex_to_md5(flow->protos.tls_quic.ja3_server,
                      sizeof(flow->protos.tls_quic.ja3_server), dst);
}

/* TLS version: 0x0303=TLS1.2, 0x0304=TLS1.3. */
uint16_t sg_ndpi_flow_tls_version(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return flow->protos.tls_quic.ssl_version;
}

/* TLS first-cert SHA1 fingerprint (20 bytes). */
void sg_ndpi_flow_tls_cert_sha1(const struct ndpi_flow_struct *flow,
                                uint8_t dst[20]) {
    if (!flow) { memset(dst, 0, 20); return; }
    memcpy(dst, flow->protos.tls_quic.sha1_certificate_fingerprint, 20);
}

/* HTTP method enum → u8. See ndpi_http_method enum in ndpi_typedefs.h. */
uint8_t sg_ndpi_flow_http_method(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return (uint8_t)flow->http.method;
}

/* HTTP response status code (200, 404, etc.). */
uint16_t sg_ndpi_flow_http_status(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return flow->http.response_status_code;
}

/* DNS answer IPs: copies up to 4 addresses (IPv4=4B, IPv6=16B) into a
 * flat 64-byte buffer. Layout: for each answer, if IPv4 → 4 bytes
 * (followed by 12 zero bytes to fill 16-byte slot), if IPv6 → 16 bytes.
 * Returns number of answers written (0-4). */
uint8_t sg_ndpi_flow_dns_answers(const struct ndpi_flow_struct *flow,
                                 uint8_t dst[64]) {
    memset(dst, 0, 64);
    if (!flow) return 0;
    uint8_t n = flow->protos.dns.num_rsp_addr;
    if (n > 4) n = 4; /* MAX_NUM_DNS_RSP_ADDRESSES */
    for (uint8_t i = 0; i < n; i++) {
        uint8_t *slot = dst + (i * 16);
        if (flow->protos.dns.is_rsp_addr_ipv6[i]) {
            memcpy(slot, &flow->protos.dns.rsp_addr[i].ipv6, 16);
        } else {
            /* IPv4: store in first 4 bytes, rest already zeroed */
            memcpy(slot, &flow->protos.dns.rsp_addr[i].ipv4, 4);
        }
    }
    return n;
}

/* ─── v6 extended field extractors ────────────────────────────────── */

/* JA4 client fingerprint (37-char string, NUL-padded). Returns bytes written. */
size_t sg_ndpi_flow_ja4_client(const struct ndpi_flow_struct *flow,
                               char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    return copy_str(flow->protos.tls_quic.ja4_client, dst, dst_len);
}

/* SSH HASSH client fingerprint (32-char hex). Returns bytes written. */
size_t sg_ndpi_flow_ssh_hassh_client(const struct ndpi_flow_struct *flow,
                                     char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    return copy_str(flow->protos.ssh.hassh_client, dst, dst_len);
}

/* SSH HASSH server fingerprint (32-char hex). Returns bytes written. */
size_t sg_ndpi_flow_ssh_hassh_server(const struct ndpi_flow_struct *flow,
                                     char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    return copy_str(flow->protos.ssh.hassh_server, dst, dst_len);
}

/* TLS negotiated ALPN (heap-allocated by nDPI, e.g. "h2"). */
size_t sg_ndpi_flow_tls_alpn(const struct ndpi_flow_struct *flow,
                             char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->protos.tls_quic.negotiated_alpn;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* TLS certificate issuer DN (heap-allocated by nDPI). */
size_t sg_ndpi_flow_tls_issuer_dn(const struct ndpi_flow_struct *flow,
                                  char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->protos.tls_quic.issuerDN;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* TLS certificate subject DN (heap-allocated by nDPI). */
size_t sg_ndpi_flow_tls_subject_dn(const struct ndpi_flow_struct *flow,
                                   char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->protos.tls_quic.subjectDN;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* HTTP URL (heap-allocated by nDPI, unencrypted HTTP only). */
size_t sg_ndpi_flow_http_url(const struct ndpi_flow_struct *flow,
                             char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->http.url;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* HTTP User-Agent (heap-allocated by nDPI). */
size_t sg_ndpi_flow_http_user_agent(const struct ndpi_flow_struct *flow,
                                    char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->http.user_agent;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* HTTP response Content-Type (heap-allocated by nDPI). */
size_t sg_ndpi_flow_http_content_type(const struct ndpi_flow_struct *flow,
                                      char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->http.content_type;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}

/* HTTP response Server header (heap-allocated by nDPI). */
size_t sg_ndpi_flow_http_server(const struct ndpi_flow_struct *flow,
                                char *dst, size_t dst_len) {
    if (!flow || !dst || dst_len == 0) { if (dst && dst_len) memset(dst, 0, dst_len); return 0; }
    const char *src = flow->http.server;
    if (!src) { memset(dst, 0, dst_len); return 0; }
    return copy_str(src, dst, dst_len);
}
