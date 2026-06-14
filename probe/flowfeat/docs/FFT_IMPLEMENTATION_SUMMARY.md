# FFT Analysis Implementation for Packet Inter-Arrival Times

## Overview

This implementation adds FFT (Fast Fourier Transform) analysis of packet inter-arrival times (IAT) to the lizprobe network analysis tool. The system extracts the top 10 frequency components ranked by magnitude and applies arctan transformation to create features suitable for machine learning applications.

## Features Implemented

### 1. FFT Analysis for Three Different Perspectives

1. **Upstream IAT Analysis**: FFT analysis of inter-arrival times for packets from client to server
2. **Downstream IAT Analysis**: FFT analysis of inter-arrival times for packets from server to client  
3. **Overall Flow IAT Analysis**: FFT analysis of inter-arrival times for all packets in chronological order

### 2. Feature Extraction

- **Top 10 Frequency Components**: Extracts the 10 most significant frequency components by magnitude
- **Arctan Transformation**: Applies `arctan(frequency)` to each top frequency component
- **Machine Learning Ready**: Produces fixed-size feature vectors suitable for ML models

### 3. Output Integration

The FFT features are integrated into the existing JSON output format:

```json
{
  "up_iat_fft_features": [0.000000, 1.504892, 1.566082, ...],
  "down_iat_fft_features": [0.000000, 1.234567, 1.456789, ...],
  "flow_iat_fft_features": [0.000000, 1.345678, 1.567890, ...]
}
```

## Implementation Details

### Core Components

1. **FFTAnalyzer Class** (`src/utils/FFTAnalyzer.cpp`)
   - Implements Cooley-Tukey FFT algorithm
   - Handles windowing (Hanning window) for better frequency resolution
   - Zero-padding to next power of 2 for efficient computation
   - Automatic sampling rate calculation from IAT data

2. **ConnectionTracker Integration** (`src/ConnectionTracker.cpp`)
   - Added FFT analysis to existing IAT statistics calculation
   - Computes FFT features when connections are finalized
   - Handles chronological ordering for overall flow analysis

3. **Output Integration** (`src/LoggerManager.cpp`)
   - Added FFT feature arrays to JSON output
   - Maintains backward compatibility with existing output format

### Algorithm Details

1. **Data Preprocessing**:
   - Minimum 8 samples required for meaningful FFT analysis
   - Zero-padding to next power of 2 for efficient computation
   - Optional Hanning windowing to reduce spectral leakage

2. **FFT Computation**:
   - Recursive Cooley-Tukey algorithm implementation
   - Computes magnitude spectrum from complex FFT coefficients
   - Calculates frequency bins based on sampling rate

3. **Feature Extraction**:
   - Ranks frequency components by magnitude (descending order)
   - Selects top 10 components
   - Applies arctan transformation: `arctan(frequency)`
   - Returns fixed-size 10-dimensional feature vector

### Sampling Rate Calculation

The sampling rate is automatically calculated as the inverse of the average inter-arrival time:

```cpp
sampling_rate = 1.0 / (average_iat + epsilon)
```

This approach adapts to different traffic patterns and provides meaningful frequency analysis.

## Usage Examples

### Test Results

Using a test sequence of 32 IAT samples, the system produces:

```
Top 10 Frequency Components (ranked by magnitude):
Rank | Frequency (Hz) | Magnitude | Arctan Feature
-----|----------------|-----------|---------------
   1 |         0.0000 |    0.0321 |      0.000000
   2 |        15.1515 |    0.0170 |      1.504892
   3 |       212.1211 |    0.0092 |      1.566082
   ...
```

### Integration with Existing Workflow

The FFT analysis is automatically computed when:
1. A connection is completed (TCP FIN/RST)
2. A connection times out
3. UDP flows expire
4. The system is shut down (force flush)

## Performance Considerations

1. **Computational Complexity**: O(N log N) where N is the padded sequence length
2. **Memory Usage**: Minimal additional memory overhead
3. **Minimum Data Requirement**: 8 samples minimum for meaningful analysis
4. **Automatic Optimization**: Zero-padding to power of 2 for efficient computation

## Configuration Options

The FFTAnalyzer supports configuration options:

```cpp
FFTAnalyzer analyzer;
analyzer.setMinSamples(16);        // Minimum samples (default: 8)
analyzer.setWindowing(true);       // Enable Hanning window (default: true)
```

## Output Format

Each connection record now includes three FFT feature arrays:

- `up_iat_fft_features`: Upstream (client→server) FFT features
- `down_iat_fft_features`: Downstream (server→client) FFT features  
- `flow_iat_fft_features`: Overall flow (chronological) FFT features

Each array contains exactly 10 floating-point values representing the arctan of the top 10 frequency components.

## Applications

These FFT features can be used for:

1. **Traffic Classification**: Distinguish between different application types
2. **Anomaly Detection**: Identify unusual traffic patterns
3. **QoS Analysis**: Understand traffic periodicity and patterns
4. **Network Forensics**: Analyze communication patterns
5. **Machine Learning**: Feature vectors for ML-based network analysis

## Building and Testing

```bash
# Build the main application
make clean && make

# Build and run the FFT test
g++ -std=c++17 -Wall -g -I./include -c test_fft.cpp -o test_fft.o
g++ -o test_fft test_fft.o build/src/utils/FFTAnalyzer.o
./test_fft
```

## Backward Compatibility

The implementation maintains full backward compatibility:
- Existing output fields remain unchanged
- New FFT features are added as additional fields
- No breaking changes to existing APIs
- Optional feature that doesn't affect core functionality

## Future Enhancements

Potential improvements could include:
1. Configurable number of top frequency components (not just 10)
2. Additional frequency domain features (spectral centroid, bandwidth, etc.)
3. Adaptive windowing based on traffic characteristics
4. Real-time FFT analysis for streaming data
5. GPU acceleration for large-scale analysis
