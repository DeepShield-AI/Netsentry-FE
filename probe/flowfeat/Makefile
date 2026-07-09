# PcapPlusPlus install prefix. Override per host, e.g.:
#   make PCAPPP=/opt/pcapplusplus
# Headers expected in $(PCAPPP)/include, libraries in $(PCAPPP)/lib.
PCAPPP ?= /usr/local

CXX      := g++
CXXFLAGS := -std=c++17 -Wall -g \
            -I$(PCAPPP)/include \
            -I./include

LDFLAGS  := -L$(PCAPPP)/lib \
            -lPacket++ -lPcap++ -lCommon++ -lpcap -lpthread -lfftw3

SRC_DIRS := src src/utils src/parsers
BUILD_DIR := build

# main program source files
MAIN_SRCS := main.cpp $(foreach dir,$(SRC_DIRS),$(wildcard $(dir)/*.cpp))
MAIN_OBJS := $(patsubst %.cpp,$(BUILD_DIR)/%.o,$(MAIN_SRCS))

TARGET := netsentry-flowfeat

all: $(TARGET)

$(TARGET): $(MAIN_OBJS)
	@echo "Linking $@ ..."
	$(CXX) -o $@ $^ $(LDFLAGS)



$(BUILD_DIR)/%.o: %.cpp
	@mkdir -p $(dir $@)
	$(CXX) $(CXXFLAGS) -c $< -o $@

clean:
	rm -rf $(BUILD_DIR) $(TARGET)

.PHONY: all clean