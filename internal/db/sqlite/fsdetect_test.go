package sqlite

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestClassifyLinux(t *testing.T) {
	tests := []struct {
		magic uint32
		want  FSInfo
	}{
		{0xEF53, FSInfo{"ext4", true}},
		{0x58465342, FSInfo{"xfs", true}},
		{0x9123683E, FSInfo{"btrfs", true}},
		{0x2FC12FC1, FSInfo{"zfs", true}},
		{0xF2F52010, FSInfo{"f2fs", true}},
		{0xCA451A4E, FSInfo{"bcachefs", true}},
		{0x01021994, FSInfo{"tmpfs", true}},
		{0x794C7630, FSInfo{"overlay", true}},
		{0x6969, FSInfo{"nfs", false}},
		{0x517B, FSInfo{"smb", false}},
		{0xFF534D42, FSInfo{"cifs", false}},
		{0xFE534D42, FSInfo{"smb2", false}},
		{0x0BD00BD0, FSInfo{"lustre", false}},
		{0x47504653, FSInfo{"gpfs", false}},
		{0x00C36400, FSInfo{"ceph", false}},
		{0x19830326, FSInfo{"beegfs", false}},
		{0x65735546, FSInfo{"fuse", false}},
		{0x5346414F, FSInfo{"afs", false}},
		{0x6B414653, FSInfo{"afs", false}},
		{0x01021997, FSInfo{"9p", false}},
		{0x2BAD1DEA, FSInfo{"0x2bad1dea", false}},
	}
	for _, tt := range tests {
		t.Run(tt.want.Name, func(t *testing.T) {
			if got := classifyLinux(tt.magic); got != tt.want {
				t.Errorf("classifyLinux(%#x) = %+v, want %+v", tt.magic, got, tt.want)
			}
		})
	}
}

func TestClassifyDarwin(t *testing.T) {
	tests := []struct {
		name string
		want FSInfo
	}{
		{"apfs", FSInfo{"apfs", true}},
		{"hfs", FSInfo{"hfs", true}},
		{"nfs", FSInfo{"nfs", false}},
		{"smbfs", FSInfo{"smbfs", false}},
		{"macfuse", FSInfo{"macfuse", false}},
		{"exfat", FSInfo{"exfat", false}},
		{"", FSInfo{"", false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyDarwin(tt.name); got != tt.want {
				t.Errorf("classifyDarwin(%q) = %+v, want %+v", tt.name, got, tt.want)
			}
		})
	}
}

func TestLocalFilesystemsAreThoseOfTheContract(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/CONTRACT.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := func(system, name string) []string {
		row := regexp.MustCompile(`(?m)^ *\| ` + system + ` \|[^|]*\|(.*)\|$`).FindStringSubmatch(string(doc))
		if row == nil {
			t.Fatalf("docs/CONTRACT.md §2 has no row for %s", system)
		}
		names := regexp.MustCompile("`"+name+"`").FindAllString(row[1], -1)
		for i := range names {
			names[i] = strings.Trim(names[i], "`")
		}
		return names
	}

	var inContract, inCode []uint32
	for _, text := range listed("Linux", "0x[0-9A-F]+") {
		magic, err := strconv.ParseUint(text, 0, 32)
		if err != nil {
			t.Fatal(err)
		}
		inContract = append(inContract, uint32(magic))
	}
	for magic, info := range linuxFS {
		if info.Local {
			inCode = append(inCode, magic)
		}
	}
	slices.Sort(inContract)
	slices.Sort(inCode)
	if !slices.Equal(inCode, inContract) {
		t.Errorf("local filesystems of Linux in the code %#x\nin the contract %#x", inCode, inContract)
	}

	darwin := listed("macOS", "[a-z]+")
	if len(darwin) == 0 {
		t.Error("the contract names no local filesystem of macOS")
	}
	for _, name := range darwin {
		if !classifyDarwin(name).Local {
			t.Errorf("%s is local in the contract and not in the code", name)
		}
	}
}

func TestDetectRealFilesystem(t *testing.T) {
	info, err := detectFS(t.TempDir())
	if err != nil {
		t.Fatalf("detectFS: %v", err)
	}
	if info.Name == "" || !info.Local {
		t.Errorf("the test's temporary directory is on %+v, want a named local filesystem", info)
	}
}
