package recipe

import (
	"fmt"
	"net"
	"net/url"
)

func (t Target) validateControllerURL() error {
	if t.ControllerURL == "" {
		return nil
	}
	u, err := url.Parse(t.ControllerURL)
	if err != nil {
		return fmt.Errorf("invalid controller_url: %w", err)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || ip == nil || !ip.IsLoopback() || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("controller_url must be a plain HTTP loopback IP address")
	}
	if t.Platform != "windows" || t.Driver == "sim" {
		return fmt.Errorf("controller_url requires a native Windows target")
	}
	return nil
}
