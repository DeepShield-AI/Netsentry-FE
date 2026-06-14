- 流量特征，可以参考CCS21
    - ccs21 设计了一个基于协议的向量，每个协议设计为了固定长度和字段
    - lzprobe 生成基于多维度特征的向量，支持自定义交叉特征
        - 总体分为3部分，依次是流统计特征、协议DPI特征、应用行为建模
        - 具体可以包括
            - 基础流特征: src_ip, dst_ip, proto, src_port, dst_port, 方向...
            - 流量统计: duration, pkt_count, byte_count, avg_pkt_len, flow_rate...
            - DPI特征: tls_sni, ja3, alpn, http_user_agent, http_method
            - 行为字段
                - TLS上下文: version, subject, issuer, validity_days, resumed
                - 双向连接行为: missed_bytes, state_history, orig_pkts, resp_bytes
                - DNS行为统计特征: query_count, ttl_avg, entropy, cname_chain_len
            - 自定义交叉特征，可以融合协议行为+上下文逻辑
                - is_quic_without_sni、conn_before_dns、high_entropy_dns: 可以用于恶意流量检测
                    - 正常应用（如 Chrome、YouTube）使用 QUIC 时会提供 SNI，隐藏 SNI 可能表示 VPN、恶意软件或匿名代理
                - domain_category_sni: TLS_SNI 字段 + 自定义域名类别库（如 publicsuffix + GeoIP + CDN 列表）
                    - 将 SNI 映射到所属类型，如 cdn.cloudflare.net -> CDN，可区分是否为媒体/CDN托管型服务
                - repeat_dns_queries: 短时间内重复 DNS 查询，表明域名有缓存控制
	                - 识别周期性主动连接类应用，WhatsApp 等社交类应用会频繁轮询服务器

            - elasticsearch
            - 有状态的特征构建
            - xNIDS 凸显最重要的特征
            - 为每一个应用进行建模，SHAP筛选构建，然后提出新的建模方式
            
- 系统workflow：
    - PCAP 输入 -> 多引擎解析 -> 特征融合 -> 应用分类

- 功能限制
    - nprobe的度协议识别（DPI）、性能分析等受限
    - 使用 Zeek/Wireshark 替代并优化 DPI
- 流特征建模固定
    - 输出字段偏向 NetFlow/IPFIX，不支持自定义解析逻辑
    - 引入灵活插件机制（如 WASM）
- 上下文理解能力缺失
    - nprobe无法关联流间语义，缺乏状态追踪
    - 可以使用 Zeek 的事件驱动机制补足
- 无法深层次解析流量
  - 无法直接解析 HTTP body、TLS handshake
  - 调用 zeek 精细解析
- 对非IP流量支持弱
   - 如 VLAN、MPLS、GRE 不稳定
   - 可利用 libpcap 或 Wireshark 插件拓展层次


- lz_probe/
├── main                             # 主控制器
├── config.yaml                      # 配置文件（路径、字段名等）
├── engines/
│   ├── run_nprobe                   # 调用 nProbe 解析 PCAP
│   ├── run_zeek                     # 调用 Zeek 解析 PCAP
│   └── pcap_precheck                # 验证 PCAP 文件格式、合法性
├── parsers/
│   ├── parser_nprobe                # 解析 nProbe 输出
│   ├── parser_zeek                  # 解析 Zeek 输出
│   └── align_logs                   # 五元组 + 时间窗口匹配
├── builder/  
│   ├── feature_builder              # 特征融合模块
│   ├── customized_feature_builder   # 自定义交叉特征构建
│   └── encoder                      # 特征编码器（one-hot, norm 等）
├── data/
│   └── input.pcap                   # 原始 pcap 文件
│   └── read_pcap                    # 命令行解析和读取
├── output/
│   ├── nprobe_output.json           # nProbe 输出
│   ├── logs/                        # 输出目录    
│   ├── conn.log, tls.log,             
│   └── features.csv                 # 最终特征向量（统计特征，DPI，行为特征）
└── requirements.txt


得考虑数据链路层，
可以使用libpcap抓包，但是包解析还是自己来

- 完成传输层协议解析
- 应用层协议解析
- 确定输出字段和格式
    - json格式
    - 

完整tcp，ip统计特征提取
arp，802.11，ethernet数据链路层

配置
定义zlog输出
- ip 拓展
- mac 提取
- arp
- 场景有点理想 方法有也比较简单
专利 软著 
6页
- arp ethernet rarp
- wireshark
- RARP 有以下几个问题：
	1. 需要操作系统内核层支持，配置复杂。
	2. 只能返回 IP，不能返回其他信息（如网关、DNS）。
	3. 被更强大、更灵活的 BOOTP 和 DHCP 所替代。
- IP， TCP， UDP， TLS
- ARP
- ICMP

- 框架设计提纲

- lyprobe:
    - 采集引擎
    - 数据库保存：包特征，流特征，原始字节的一部分
    - 分析引擎
    - dpdk抓包
    - 码率，延迟推断
    - 算法库
    - 更细一些的
        - QoS, QoE
    - 展示
    - http/2, http/3

- 0830
    - 应用分类的介绍
    - connection的建立
    - ICC
    - 上传
    - 专利
- 0901
    - 加的地段有什么作用
    - 有什么意义，别人行不行
