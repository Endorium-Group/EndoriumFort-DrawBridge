package main

// Mounting the local drive URL with each OS's own WebDAV client:
//   Windows  net use <letter>: <url>   (WebClient service, built in)
//   macOS    mount_webdav into ~/EndoriumFort/<name>
//   Linux    gio mount dav://...       (GVfs: Files / Nautilus and friends)
// The commands are built by driveMountPlan so they can be tested anywhere;
// mountDrive runs them.

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"strings"
)

type mountPlan struct {
	mount    []string
	unmount  []string // filled after mounting when it depends on the result
	mkdir    string   // directory to create first (macOS)
	location string   // what the user opens
}

var unsafeNameChars = regexp.MustCompile(`[^\p{L}\p{N} ._-]+`)

func safeDriveName(name string) string {
	clean := strings.TrimSpace(unsafeNameChars.ReplaceAllString(name, "_"))
	clean = strings.Trim(clean, ".")
	if clean == "" {
		return "EndoriumFort"
	}
	if len(clean) > 60 {
		clean = clean[:60]
	}
	return clean
}

var driveLetterRE = regexp.MustCompile(`^[A-Za-z]$`)

func driveMountPlan(goos, localURL, name, letter, home string) (mountPlan, error) {
	switch goos {
	case "windows":
		target := "*"
		if letter != "" {
			if !driveLetterRE.MatchString(letter) {
				return mountPlan{}, fmt.Errorf("lettre de lecteur invalide : %q", letter)
			}
			target = strings.ToUpper(letter) + ":"
		}
		return mountPlan{mount: []string{"net", "use", target, localURL, "/persistent:no"}, location: target}, nil
	case "darwin":
		// path, not filepath: the plan targets macOS whatever the host (tests run on Windows too).
		dir := path.Join(home, "EndoriumFort", safeDriveName(name))
		return mountPlan{
			mkdir:    dir,
			mount:    []string{"mount_webdav", "-S", "-v", safeDriveName(name), localURL, dir},
			unmount:  []string{"umount", dir},
			location: dir,
		}, nil
	case "linux", "freebsd":
		u, err := url.Parse(localURL)
		if err != nil {
			return mountPlan{}, err
		}
		u.Scheme = "dav"
		return mountPlan{
			mount:    []string{"gio", "mount", u.String()},
			unmount:  []string{"gio", "mount", "-u", u.String()},
			location: u.String(),
		}, nil
	}
	return mountPlan{}, fmt.Errorf("montage automatique non pris en charge sur %s", goos)
}

var netUseLetterRE = regexp.MustCompile(`\b([A-Z]):`)

// mountDrive mounts and returns how to unmount, and where the drive is.
func mountDrive(localURL, name, letter string) (unmount func(), location string, err error) {
	home, _ := os.UserHomeDir()
	plan, err := driveMountPlan(runtime.GOOS, localURL, name, letter, home)
	if err != nil {
		return nil, "", err
	}
	if _, err := exec.LookPath(plan.mount[0]); err != nil {
		return nil, "", fmt.Errorf("%s introuvable : montez %s avec votre client WebDAV", plan.mount[0], localURL)
	}
	if plan.mkdir != "" {
		if err := os.MkdirAll(plan.mkdir, 0o700); err != nil {
			return nil, "", err
		}
	}
	out, err := exec.Command(plan.mount[0], plan.mount[1:]...).CombinedOutput()
	if err != nil {
		return nil, "", fmt.Errorf("%s : %v : %s", strings.Join(plan.mount[:2], " "), err, strings.TrimSpace(string(out)))
	}
	location = plan.location
	unmountCmd := plan.unmount
	if runtime.GOOS == "windows" {
		// "net use *" picks the letter: read it back from the output.
		if location == "*" {
			m := netUseLetterRE.FindStringSubmatch(string(out))
			if m == nil {
				return nil, "", errors.New("lettre de lecteur introuvable dans la sortie de net use")
			}
			location = m[1] + ":"
		}
		unmountCmd = []string{"net", "use", location, "/delete", "/y"}
	}
	return func() {
		if out, err := exec.Command(unmountCmd[0], unmountCmd[1:]...).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "Démontage de %s en échec : %v %s\n", location, err, strings.TrimSpace(string(out)))
		}
	}, location, nil
}
