package main

import (
	"errors"
	"log"
	"os"
	"strconv"
)

func localWebAddress(raw string, set bool, ip string, ipSet bool) (string, error) {
	if !ipSet {
		ip = "127.0.0.1"
	} else if ip != "127.0.0.1" && ip != "127.0.0.2" {
		return "", errors.New("TASKCLOUD_LOOPBACK_IP must be 127.0.0.1 or 127.0.0.2")
	}
	if !set {
		return ip + ":8787", nil
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return "", errors.New("TASKCLOUD_PORT must be a decimal port number from 1 to 65535")
		}
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		return "", errors.New("TASKCLOUD_PORT must be a decimal port number from 1 to 65535")
	}
	return ip + ":" + strconv.FormatUint(port, 10), nil
}

func configuredWebAddress() string {
	port, portSet := os.LookupEnv("TASKCLOUD_PORT")
	ip, ipSet := os.LookupEnv("TASKCLOUD_LOOPBACK_IP")
	host, err := localWebAddress(port, portSet, ip, ipSet)
	if err != nil {
		log.Fatal(err)
	}
	return host
}

var host = configuredWebAddress()
var baseURL = "http://" + host
