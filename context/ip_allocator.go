// SPDX-FileCopyrightText: 2022-present Intel Corporation
// Copyright 2019 free5GC.org
//
// SPDX-License-Identifier: Apache-2.0

package context

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"

	"github.com/omec-project/smf/logger"
)

// IPAllocator hands out the UE addresses of one DNN's pool.
//
// A method can be reached on an allocator that has no pool: buildSnssaiSmfInfo stores a DNN whose
// ipDomain carries no usable ueSubnet with UeIPAllocator nil, and an SMContext read back from
// MongoDB carries an allocator that marshalled as {}, the type having only unexported fields.
// Each method answers such a receiver instead of dereferencing it.
type IPAllocator struct {
	ipNetwork *net.IPNet
	g         *_IDPool
}

func NewIPAllocator(cidr string) (*IPAllocator, error) {
	allocator := &IPAllocator{}

	if _, ipnet, err := net.ParseCIDR(cidr); err != nil {
		logger.CtxLog.Debugf("Failed to parse CIDR %q: %v", cidr, err)
		return nil, err
	} else {
		allocator.ipNetwork = ipnet
		logger.CtxLog.Debugf("IPAllocator: initialized ipNetwork=%v, network=%s, mask=%s", allocator.ipNetwork,
			allocator.ipNetwork.IP, allocator.ipNetwork.Mask)
	}
	allocator.g = newIDPool(1, 1<<int64(32-maskBits(allocator.ipNetwork.Mask))-2)
	logger.CtxLog.Debugf("IPAllocator: g initialized=%t, ipNetwork=%v", allocator.g != nil, allocator.ipNetwork)

	return allocator, nil
}

func maskBits(mask net.IPMask) int {
	var cnt int
	for _, b := range mask {
		for b != 0 {
			cnt += int(b & 1)
			b >>= 1
		}
	}
	return cnt
}

// IPAddrWithOffset add offset on base ip
func IPAddrWithOffset(ip net.IP, offset int) net.IP {
	retIP := make(net.IP, len(ip))
	copy(retIP, ip)
	logger.CtxLog.Debugf("IPAddrWithOffset: Base IP: %s, Offset: %d", ip.String(), offset)
	var carry int
	for i := len(retIP) - 1; i >= 0; i-- {
		if offset == 0 {
			break
		}

		val := int(retIP[i]) + carry + offset%256
		retIP[i] = byte(val % 256)
		carry = val / 256
		logger.CtxLog.Debugf("IPAddrWithOffset: byte[%d] updated to %d, carry: %d, remaining offset: %d", i, retIP[i], carry, offset/256)

		offset /= 256
	}
	logger.CtxLog.Infof("IPAddrWithOffset: Resulting IP: %s", retIP.String())
	return retIP
}

// IPAddrOffset calculate the input ip with base ip offset
func IPAddrOffset(in, base net.IP) int {
	offset := 0
	exp := 1
	for i := len(base) - 1; i >= 0; i-- {
		offset += int(in[i]-base[i]) * exp
		exp *= 256
	}
	return offset
}

// StaticIpForImsi returns the address configured for imsi in staticIpInfo, or nil for none.
func (a *IPAllocator) StaticIpForImsi(imsi string) net.IP {
	if a.g.staticIps == nil {
		return nil
	}
	ipStr := (*a.g.staticIps)[imsi]
	if ipStr == "" {
		return nil
	}
	return net.ParseIP(ipStr).To4()
}

// Allocate will allocate the IP address and returns it
func (a *IPAllocator) Allocate(imsi string) (net.IP, error) {
	// No pool, no addresses; the caller answers this error with IpAllocError.
	if a == nil || a.g == nil || a.ipNetwork == nil {
		return nil, errors.New("ip allocation failed: this DNN has no usable UE subnet")
	}

	// check if static IP already reserved for this IMSI
	if ip := a.StaticIpForImsi(imsi); ip != nil {
		return ip, nil
	}

	// The offset is the address's place in the pool; nothing is added to it. The old
	// (SMF_COUNT-1)*5000 shift meant a range per instance, but SMF_COUNT counts starts and not
	// instances (see SetupSmfCollection), so it did not survive a restart; nothing bounded it by
	// the pool either, and Release and BlockIp never applied it.
	offset, err := a.g.allocate()
	if err != nil {
		return nil, fmt.Errorf("ip allocation failed: %w", err)
	}

	ip := IPAddrWithOffset(a.ipNetwork.IP, int(offset))
	logger.CtxLog.Infof("allocated UE address %v, offset %v in pool %v", ip, offset, a.ipNetwork)

	return ip, nil
}

func (a *IPAllocator) ReserveStaticIps(ips *map[string]string) {
	if a == nil || a.g == nil || a.ipNetwork == nil {
		return
	}

	a.g.staticIps = ips
	for _, ipStr := range *ips {
		if ip := net.ParseIP(ipStr).To4(); ip != nil {
			// block static IPs in pool to avoid dynamic allocation
			a.BlockIp(ip)
		}
	}
}

func (a *IPAllocator) BlockIp(ip net.IP) {
	if a == nil || a.g == nil || a.ipNetwork == nil {
		return
	}

	offset := IPAddrOffset(ip, a.ipNetwork.IP)
	logger.CtxLog.Debugf("IPAllocator: blocking IP %s, offset=%d", ip.String(), offset)
	a.g.block(int64(offset))
}

func (a *IPAllocator) Release(imsi string, ip net.IP) {
	// There is no pool to return the address to, so the release is skipped and logged rather
	// than passed over. Reconciling the running pool with restored sessions is out of scope.
	if a == nil || a.g == nil || a.ipNetwork == nil {
		logger.CtxLog.Warnf("cannot release UE address %v for %s: this allocator has no pool, "+
			"so the release is skipped", ip, imsi)

		return
	}

	// Don't release static IPs
	if a.StaticIpForImsi(imsi) != nil {
		return
	}

	offset := IPAddrOffset(ip, a.ipNetwork.IP)
	logger.CtxLog.Debugf("IPAllocator: Calculated offset %d for IP %s", offset, ip.String())
	a.g.release(int64(offset))
	logger.CtxLog.Infof("IPAllocator: Released IP %s (offset %d) for IMSI %s", ip.String(), offset, imsi)
}

type _IDPool struct {
	staticIps *map[string]string // map of [imsi]ip
	isUsed    map[int64]bool
	minValue  int64
	maxValue  int64
	index     int64
	lock      sync.Mutex
}

func newIDPool(minValue int64, maxValue int64) (idPool *_IDPool) {
	idPool = new(_IDPool)
	idPool.minValue = minValue
	idPool.maxValue = maxValue
	idPool.isUsed = make(map[int64]bool)
	smfCountStr := os.Getenv("SMF_COUNT")
	if smfCountStr == "" {
		smfCountStr = "1"
	}
	smfCount, err := strconv.Atoi(smfCountStr)
	if err != nil {
		logger.CtxLog.Errorf("failed to convert SMF_COUNT to int: %v", err)
	}
	idPool.index = int64((smfCount-1)*2500 + 1)
	return idPool
}

func (i *_IDPool) allocate() (id int64, err error) {
	i.lock.Lock()
	defer i.lock.Unlock()
	logger.CtxLog.Debugf("IDPool ALLOCATE START >>> index=%d min=%d max=%d usedCount=%d", i.index, i.minValue, i.maxValue, len(i.isUsed))
	smfCountStr := os.Getenv("SMF_COUNT")
	if smfCountStr == "" {
		smfCountStr = "1"
	}
	smfCount, err := strconv.Atoi(smfCountStr)
	logger.CtxLog.Debugf("IDPool ALLOCATE START >>> smfCount=%d", smfCount)
	if err != nil {
		logger.CtxLog.Errorf("failed to convert SMF_COUNT to int: %v", err)
	}
	for id = i.index; id <= i.maxValue; id++ {
		logger.CtxLog.Debugf("IDPool LOOP >>> trying id=%d (index=%d max=%d)", id, i.index, i.maxValue)
		if _, exist := i.isUsed[id]; !exist {
			logger.CtxLog.Debugf("IDPool LOOP >>> id=%d already in use, continue", id)
			i.isUsed[id] = true
			i.index = (id % i.maxValue) + 1
			if i.index == 1 {
				i.index = int64((smfCount-1)*2500 + 1)
			}
			return id, nil
		} else {
			logger.CtxLog.Debugf("IDPool: ID %d already in use", id)
		}
	}

	logger.CtxLog.Debugf("IDPool WRAP >>> index reset from %d to minValue=%d", i.index, i.minValue)
	id_init := int64((smfCount-1)*2500 + 1)
	if id_init <= i.maxValue {
		for id = id_init; id <= i.index; id++ {
			logger.CtxLog.Debugf("IDPool WRAP LOOP >>> trying id=%d", id)
			if _, exist := i.isUsed[id]; !exist {
				i.isUsed[id] = true
				i.index = id + 1
				logger.CtxLog.Debugf("IDPool: Allocated ID %d (wrap-around), next index set to %d", id, i.index)
				return id, nil
			} else {
				logger.CtxLog.Debugf("IDPool: ID %d already in use (wrap-around)", id)
			}
		}
	}
	logger.CtxLog.Errorln("IDPool EXHAUSTED >>> no free IDs (used=%d maxValue=%d)", len(i.isUsed), i.maxValue)
	logger.CtxLog.Errorln("IDPool: No available value range to allocate ID")
	return 0, errors.New("no available value range to allocate id")
}

func (i *_IDPool) block(id int64) {
	i.lock.Lock()
	defer i.lock.Unlock()
	i.isUsed[id] = true
}

func (i *_IDPool) release(id int64) {
	i.lock.Lock()
	defer i.lock.Unlock()
	delete(i.isUsed, id)
}
