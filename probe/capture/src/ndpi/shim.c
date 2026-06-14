/*
 * shim.c: thin C glue between Rust and libndpi.
 *
 * We deliberately do NOT mirror the entire `ndpi_flow_struct` (~5 KB,
 * frequently changing across nDPI versions) in Rust. Instead this shim
 * exposes a small, version-stable extraction API:
 *
 *   - sg_ndpi_flow_sizeof():       allocation size for a flow context
 *   - sg_ndpi_flow_risk(flow):     u64 risk bitmap
 *   - sg_ndpi_flow_host(flow,...): copies host_server_name into a buffer
 *
 * Build: invoked by build.rs via the `cc` crate; only compiled when the
 * `ndpi` cargo feature is enabled.
 */

#include <stddef.h>
#include <stdint.h>
#include <string.h>

#include <ndpi/ndpi_api.h>
#include <ndpi/ndpi_typedefs.h>

uint32_t sg_ndpi_flow_sizeof(void) {
    return ndpi_detection_get_sizeof_ndpi_flow_struct();
}

/* Returns the 64-bit risk bitmap from a flow. */
uint64_t sg_ndpi_flow_risk(const struct ndpi_flow_struct *flow) {
    if (!flow) return 0;
    return (uint64_t)flow->risk;
}

/* Copies host_server_name (NUL-terminated) into `dst`, truncating to
 * `dst_len-1` chars. Returns the number of bytes written (excluding NUL).
 * If the flow has no host name, writes "" and returns 0. */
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
