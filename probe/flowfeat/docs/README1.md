# LizProbe - Network Protocol Parser

A comprehensive network packet analysis tool with support for multiple protocol parsers including VXLAN, VLAN, WiFi, GRE, and more.

## Project Structure

```
lizprobe/
├── docs/                      # 📚 Documentation
│   ├── README.md             # Documentation overview
│   ├── design.md             # Project design and architecture
│   ├── README_VXLAN.md       # VXLAN parser implementation
│   ├── VLAN_PROTOCOL_PARSING.md # VLAN parser documentation
│   ├── WIFI_PARSER_IMPLEMENTATION.md # WiFi parser guide
│   └── PACKET_METADATA_STRUCTURE.md # Metadata structure docs
├── tests/                     # 🧪 Test Programs
│   ├── Makefile              # Tests build configuration
│   ├── README.md             # Tests documentation
│   ├── test_vxlan_pcpp.cpp   # VXLAN parser test
│   └── test_protocol_parser.cpp # Main protocol tests
├── src/                       # 🔧 Source Code
│   ├── parsers/              # Protocol parsers
│   │   ├── VXLANParser.cpp   # VXLAN protocol parser
│   │   ├── UDPParser.cpp     # UDP protocol parser
│   │   ├── EthernetParser.cpp # Ethernet parser
│   │   └── ...               # Other protocol parsers
│   └── utils/                # Utility functions
├── include/                   # 📋 Header Files
│   ├── parsers/              # Parser interface headers
│   ├── PacketMetadata.h      # Packet metadata structures
│   └── BaseParser.h          # Base parser class
├── logs/                      # 📝 Application Logs
│   ├── connections.log       # Connection logs
│   ├── pcap.log             # Packet capture logs
│   └── ...                  # Protocol-specific logs
├── build/                     # 🏗️ Build Output
├── Makefile                   # Main build configuration
└── main.cpp                   # Application entry point
```

## Features

### Protocol Support
- **VXLAN** - Virtual Extensible LAN protocol parsing
- **VLAN** - Virtual LAN protocol support
- **WiFi** - Wireless network frame analysis
- **GRE** - Generic Routing Encapsulation
- **TCP/UDP** - Transport layer protocols
- **IPv4/IPv6** - Network layer protocols
- **Ethernet** - Data link layer parsing

### Key Capabilities
- Automatic protocol detection and parsing
- Comprehensive packet metadata extraction
- Support for encapsulated protocols (VXLAN, GRE)
- Extensible parser architecture
- PcapPlusPlus library integration

## Quick Start

### Building the Project
```bash
# Build all targets
make clean && make

# Build specific components
make pcap_parser        # Main application
make test_protocol_parser # Protocol tests
```

### Running Tests
```bash
# Run VXLAN parser tests
cd tests
make vxlan
./test_vxlan_pcpp

# Run main protocol tests
./test_protocol_parser
```

## Documentation

- **[Documentation](docs/README.md)** - Complete documentation overview
- **[VXLAN Parser](docs/README_VXLAN.md)** - VXLAN implementation guide
- **[Tests](tests/README.md)** - Testing and validation guide

## Dependencies

- **PcapPlusPlus** - Packet capture and analysis library
- **C++17** - Modern C++ compiler
- **libpcap** - Packet capture library
- **pthread** - POSIX threads library

## Development

### Adding New Protocol Parsers
1. Create parser class inheriting from `BaseParser`
2. Implement required parsing methods
3. Add metadata structures to `PacketMetadata.h`
4. Create test programs in `tests/` directory
5. Update documentation in `docs/` directory

### Project Organization
- **Documentation**: All `.md` files go in `docs/` directory
- **Tests**: All test programs go in `tests/` directory
- **Logs**: All log files go in `logs/` directory
- **Source**: Implementation files in `src/` directory
- **Headers**: Interface definitions in `include/` directory


- **高性能网络流量采集解析系统**
- Wireshark 在线解析的性能瓶颈
	- 抓包阶段：libpcap 从内核 buffer 拿包，拷贝到用户态 buffer
	- 文件读取阶段：Wireshark 打开 pcap 文件时，用 fread() / fseek() 逐包读 => 拷贝到内存 buffer
	- 解析阶段：Wireshark 创建 tvbuff_t，还要再把数据包 copy 一份或者 wrap 成新的 buffer 结构

- 内存映射 PCAP 文件
	- 使用 mmap() 把整个 pcap 文件映射到内存
	- 这样可以直接通过指针访问包的字节，不需要 fread() 再拷贝

- 零拷贝 Buffer 设计
	- 传统方式：每个 dissector 都要复制一份数据给下层
	- 优化方式：
	    - 使用一个共享的 memory view，类似 std::span 或 const uint8_t* 指针 + 长度
	    - 协议解析只保存“切片”信息（offset+len），而不是复制数据

- 内核态 Zero-copy 捕获
    - Wireshark 用 libpcap，默认会把包从内核拷贝到用户态,可以考虑：
	- PF_RING / AF_PACKET v3：支持 mmap ring buffer，用户态直接读取内核共享内存里的包数据，无需拷贝
	- DPDK / netmap：用户态直接操作网卡 buffer，零拷贝

协议数量，完备性，session建立，握手过程，验证