package sqlite

import "fmt"

type FSInfo struct {
	Name  string
	Local bool
}

var linuxFS = map[uint32]FSInfo{
	0xEF53:     {Name: "ext4", Local: true},
	0x58465342: {Name: "xfs", Local: true},
	0x9123683E: {Name: "btrfs", Local: true},
	0x2FC12FC1: {Name: "zfs", Local: true},
	0xF2F52010: {Name: "f2fs", Local: true},
	0xCA451A4E: {Name: "bcachefs", Local: true},
	0x01021994: {Name: "tmpfs", Local: true},
	0x794C7630: {Name: "overlay", Local: true},
	0x6969:     {Name: "nfs"},
	0x517B:     {Name: "smb"},
	0xFF534D42: {Name: "cifs"},
	0xFE534D42: {Name: "smb2"},
	0x0BD00BD0: {Name: "lustre"},
	0x47504653: {Name: "gpfs"},
	0x00C36400: {Name: "ceph"},
	0x19830326: {Name: "beegfs"},
	0x65735546: {Name: "fuse"},
	0x5346414F: {Name: "afs"},
	0x6B414653: {Name: "afs"},
	0x01021997: {Name: "9p"},
}

func classifyLinux(magic uint32) FSInfo {
	if info, ok := linuxFS[magic]; ok {
		return info
	}
	return FSInfo{Name: fmt.Sprintf("0x%x", magic)}
}

func classifyDarwin(fstypename string) FSInfo {
	return FSInfo{Name: fstypename, Local: fstypename == "apfs" || fstypename == "hfs"}
}
