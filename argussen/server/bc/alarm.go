package bc

// Alarm events (Reolink's own protocol): after message 31 (empty) the camera sends message 33 with an AlarmEventList
// whenever its state changes, e.g. <status>visitor</status> while a doorbell is pressed and <status>none</status>
// about 15 s later. The first message 33 comes right away with the current state.
// They can be asked for on a video connection (Stream with Stats.OnAlarm) or on a connection of their own (Events).

import (
	"context"
	"encoding/xml"
	"strings"
	"time"
)

const (
	msgAlarmRequest = 31
	msgAlarm        = 33
)

// ParseAlarm gives the states of channel 0 in an AlarmEventList, e.g. ["visitor"] or ["md", "people"] – in lower case,
// split where the camera combines several (by comma or space). ok is false if the message is not an AlarmEventList.
func ParseAlarm(payload []byte) (states []string, ok bool) {
	var l struct {
		XMLName xml.Name `xml:"body"`
		Events  []struct {
			Channel int    `xml:"channelId"`
			Status  string `xml:"status"`
			AIType  string `xml:"AItype"`
		} `xml:"AlarmEventList>AlarmEvent"`
	}
	if err := xml.Unmarshal(payload, &l); err != nil || len(l.Events) == 0 {
		return nil, false
	}
	for _, e := range l.Events {
		if e.Channel != 0 {
			continue
		}
		for _, s := range strings.FieldsFunc(strings.ToLower(e.Status+","+e.AIType), func(r rune) bool { return r == ',' || r == ' ' }) {
			if s != "" && s != "none" {
				states = append(states, s)
			}
		}
	}
	return states, true
}

// handleAlarm decrypts a message 33 and calls onAlarm with its states.
func (c *Conn) handleAlarm(m *message, onAlarm func([]string)) {
	pay := m.rawPay
	if c.aesKey != nil && len(pay) > 0 {
		pay = c.aesCrypt(pay, false) // a copy – rawPay may be a reused buffer
	}
	if states, ok := ParseAlarm(pay); ok {
		onAlarm(states)
	}
}

func (c *Conn) askForAlarms() error {
	c.counter++
	return c.send(msgAlarmRequest, uint32(c.counter)<<16, nil, nil)
}

// Events logs in and calls onAlarm for every alarm message until ctx is cancelled or the connection dies (no video –
// for a doorbell whose video comes another way). onConnected is called once the camera has accepted the request.
func Events(ctx context.Context, addr, user, pass string, onConnected func(), onAlarm func([]string)) error {
	c, err := Dial(addr, user, pass, 15*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.askForAlarms(); err != nil {
		return err
	}
	defer func() {
		c.send(msgLogout, 0, nil, nil)
		time.Sleep(200 * time.Millisecond)
	}()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				c.nc.Close()
				return
			case <-t.C:
				c.send(msgPing, 0, nil, nil)
			}
		}
	}()
	connected := false
	for {
		c.nc.SetReadDeadline(time.Now().Add(40 * time.Second)) // pings are answered every 10 s
		m, err := c.readMsg()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		switch m.MsgID {
		case msgAlarmRequest:
			if !connected && onConnected != nil {
				connected = true
				onConnected()
			}
		case msgAlarm:
			c.handleAlarm(m, onAlarm)
		}
	}
}
