package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AC8L/patcc/internal/carried"
	"github.com/AC8L/patcc/internal/dirs"
	"github.com/AC8L/patcc/internal/hamlib"
	"github.com/AC8L/patcc/internal/serialports"
	"github.com/AC8L/patcc/internal/service"
	"github.com/AC8L/patcc/internal/store"
)

// apiModel is a radio model as the service lists it.
type apiModel struct {
	ID     int    `json:"id"`
	Mfg    string `json:"mfg"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (m apiModel) fullName() string { return m.Mfg + " " + m.Name }

// allModels lists Hamlib's own stand-ins too.
const allModels = "/api/models?test=1"

// radioFlags are the settings of a radio on the command line of add and edit.
type radioFlags struct {
	in    service.RadioInput
	model string // a number, or text
}

func (r *radioFlags) register(c *cmdline) {
	f := c.flags
	f.StringVar(&r.in.Port, "port", "", "serial port")
	f.StringVar(&r.model, "model", "", "radio model: Hamlib's number, or text from its name")
	f.IntVar(&r.in.Speed, "speed", 0, "serial speed; 0 is the model's default")
	f.StringVar(&r.in.Keying, "keying", "cat", "how to key: cat, rts, dtr or none")
	f.StringVar(&r.in.Extra, "extra", "", "more arguments for rigctld")
	f.BoolVar(&r.in.LeaveLines, "leave-lines", false, "leave RTS and DTR as Hamlib sets them; a model with hardware handshake needs this")
	f.IntVar(&r.in.TCPPort, "tcp-port", 0, "TCP port of rigctld; 0 is chosen by patcc")
	f.StringVar(&r.in.VFO, "vfo", "", `the rig's VFO in Pat: A or B; "" is the one the radio is on`)
}

// matchModels finds the models that text stands for: the one whose maker and
// name it is, or else all whose maker and name hold it. Case does not matter.
func matchModels(models []apiModel, text string) []apiModel {
	text = strings.ToLower(text)
	var whole, part []apiModel
	for _, m := range models {
		name := strings.ToLower(m.fullName())
		if name == text {
			whole = append(whole, m)
		}
		if strings.Contains(name, text) {
			part = append(part, m)
		}
	}
	if len(whole) > 0 {
		return whole
	}
	return part
}

// modelNumber is the number of the model that --model stands for. When text
// does not stand for exactly one model, the candidates are printed.
func (c *cmdline) modelNumber(cl client, text string) (int, error) {
	if id, err := strconv.Atoi(text); err == nil {
		return id, nil
	}
	var models []apiModel
	if _, err := cl.get(allModels, &models); err != nil {
		return 0, err
	}
	if len(models) == 0 {
		var state apiState
		if _, err := cl.get("/api/state", &state); err != nil {
			return 0, err
		}
		if state.Hamlib.Error != "" {
			return 0, errors.New(state.Hamlib.Error)
		}
	}
	switch found := matchModels(models, text); {
	case text != "" && len(found) == 1:
		return found[0].ID, nil
	case text != "" && len(found) > 1:
		c.printModels(found)
		return 0, fmt.Errorf("%q matches %d models; give the number of one", text, len(found))
	}
	return 0, fmt.Errorf("no radio model matches %q; \"patcc models\" lists them", text)
}

// isTestModel says whether the service's model with this number is one of
// Hamlib's stand-ins, which need no serial port. A number it does not list
// counts as one too, so that the service says what is wrong with it.
func isTestModel(cl client, id int) (bool, error) {
	var models []apiModel
	if _, err := cl.get(allModels, &models); err != nil {
		return false, err
	}
	i := slices.IndexFunc(models, func(m apiModel) bool { return m.ID == id })
	return i < 0 || hamlib.IsTest(hamlib.Model{Mfg: models[i].Mfg}), nil
}

func runAdd(env *Env, args []string) int {
	c := clientCmdline(env, "add")
	var r radioFlags
	r.register(c)
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	if r.model == "" {
		return c.usage("--model is missing")
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	var err error
	r.in.Name = rest[0]
	if r.in.Model, err = c.modelNumber(cl, r.model); err != nil {
		return c.end(err)
	}
	if r.in.Port == "" {
		test, err := isTestModel(cl, r.in.Model)
		if err != nil {
			return c.end(err)
		}
		if !test {
			return c.usage("--port is missing")
		}
	}
	data, err := cl.do(http.MethodPost, "/api/radios", r.in)
	var v service.RadioView
	return c.show(cl, data, err, &v, func() {
		fmt.Fprintf(env.Stdout, "added %s (%s) on %s\n", v.Name, v.ModelName, v.Address)
	})
}

func runEdit(env *Env, args []string) int {
	c := askingCmdline(env, "edit")
	var r radioFlags
	r.register(c)
	rename := c.flags.String("rename", "", "new name")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	name := rest[0]
	path, err := radioPath(name, "")
	if err != nil {
		return c.end(err)
	}

	// The service takes all settings: those not given stay as they are.
	var state apiState
	if _, err := cl.get("/api/state", &state); err != nil {
		return c.end(err)
	}
	i := slices.IndexFunc(state.Radios, func(v service.RadioView) bool { return v.Name == name })
	if i < 0 {
		return c.end(noRadio(name))
	}
	old := state.Radios[i]
	in := service.RadioInput{
		Name: old.Name, Port: old.Port, Model: old.Model, Speed: old.Speed, Keying: old.Keying,
		Extra: old.Extra, LeaveLines: old.LeaveLines, TCPPort: old.TCPPort, VFO: old.VFO,
	}
	given := c.flags.Changed
	if given("rename") {
		in.Name = *rename
	}
	if given("port") {
		in.Port = r.in.Port
	}
	if given("model") {
		if in.Model, err = c.modelNumber(cl, r.model); err != nil {
			return c.end(err)
		}
	}
	if given("speed") {
		in.Speed = r.in.Speed
	}
	if given("keying") {
		in.Keying = r.in.Keying
	}
	if given("extra") {
		in.Extra = r.in.Extra
	}
	if given("leave-lines") {
		in.LeaveLines = r.in.LeaveLines
	}
	if given("tcp-port") {
		in.TCPPort = r.in.TCPPort
	}
	if given("vfo") {
		in.VFO = r.in.VFO
	}

	data, err := c.confirmed(cl, http.MethodPut, path, "Change "+name+"?", in)
	var v service.RadioView
	return c.show(cl, data, err, &v, func() {
		fmt.Fprintf(env.Stdout, "%s: saved\n", v.Name)
		if v.Address != old.Address {
			printMoved(env, v)
		}
	})
}

// printMoved reminds of what patcc cannot change.
func printMoved(env *Env, v service.RadioView) {
	fmt.Fprintf(env.Stdout, "%s now has the address %s; change it in any modem that keys through the old one\n",
		v.Name, v.Address)
}

func runMove(env *Env, args []string) int {
	c := askingCmdline(env, "move")
	to := c.flags.Int("to", 0, "the TCP port; without it, the next free one")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	if c.flags.Changed("to") && *to <= 0 {
		return c.usage("--to needs a port number")
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	path, err := radioPath(rest[0], "/move")
	if err != nil {
		return c.end(err)
	}
	data, err := c.confirmed(cl, http.MethodPost, path, "Move "+rest[0]+"?", map[string]int{"port": *to})
	var v service.RadioView
	return c.show(cl, data, err, &v, func() { printMoved(env, v) })
}

func runRemove(env *Env, args []string) int {
	c := askingCmdline(env, "remove")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	path, err := radioPath(rest[0], "")
	if err != nil {
		return c.end(err)
	}
	// The service always wants a removal confirmed, and says what goes with it.
	data, err := c.confirmed(cl, http.MethodDelete, path, "Remove "+rest[0]+"?", nil)
	return c.show(cl, data, err, nil, func() {
		fmt.Fprintf(env.Stdout, "removed %s\n", rest[0])
	})
}

func runOn(env *Env, args []string) int {
	return runAction(clientCmdline(env, "on"), args, "/on", "Switch on")
}

func runOff(env *Env, args []string) int {
	return runAction(askingCmdline(env, "off"), args, "/off", "Switch off")
}

func runRestart(env *Env, args []string) int {
	return runAction(askingCmdline(env, "restart"), args, "/restart", "Restart")
}

// runAction runs a command that does one thing to one radio.
func runAction(c *cmdline, args []string, action, verb string) int {
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	path, err := radioPath(rest[0], action)
	if err != nil {
		return c.end(err)
	}
	data, err := c.confirmed(cl, http.MethodPost, path, verb+" "+rest[0]+"?", nil)
	var v service.RadioView
	return c.show(cl, data, err, &v, func() {
		fmt.Fprintf(c.env.Stdout, "%s: %s\n", v.Name, stateText(v))
	})
}

func runOutput(env *Env, args []string) int {
	c := clientCmdline(env, "output")
	rest, code, ok := c.parse(args, 1, 1)
	if !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	path, err := radioPath(rest[0], "/output")
	if err != nil {
		return c.end(err)
	}
	data, err := cl.do(http.MethodGet, path, nil)
	var lines []string
	return c.show(cl, data, err, &lines, func() {
		for _, line := range lines {
			fmt.Fprintln(env.Stdout, line)
		}
	})
}

func runModels(env *Env, args []string) int {
	c := clientCmdline(env, "models")
	rest, code, ok := c.parse(args, 0, 1)
	if !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := cl.do(http.MethodGet, allModels, nil)
	if errors.As(err, new(errNotRunning)) {
		data, err = localModels(env)
	}
	var models []apiModel
	if err == nil {
		err = cl.decode(data, &models)
	}
	if err != nil {
		return c.end(err)
	}

	if len(rest) == 1 {
		text := strings.ToLower(rest[0])
		models = slices.DeleteFunc(models, func(m apiModel) bool {
			return !strings.Contains(strings.ToLower(m.fullName()), text)
		})
		if data, err = json.Marshal(models); err != nil {
			return c.end(err)
		}
	}
	if c.json {
		c.printJSON(data)
	} else {
		c.printModels(models)
	}
	return exitDone
}

// localModels reads the models as the service would, and writes them as it does.
func localModels(env *Env) ([]byte, error) {
	folder := env.Getenv("PATCC_HAMLIB_DIR")
	if folder == "" {
		// The stored file is only read. If it cannot be, it names no folder.
		if config, err := dirs.Config(env.Getenv); err == nil {
			if file, err := store.Load(config); err == nil {
				folder = file.Settings.HamlibDir
			}
		}
	}
	var set carried.Set
	var components []carried.Component // the carried Hamlibs, when they are the ones to read
	if folder == "" {
		var err error
		if set, err = env.Carried(); err != nil {
			return nil, err
		}
		components = service.CarriedHamlibs(set)
	}
	var found []hamlib.Model
	var err error
	if len(components) > 0 {
		found, err = carriedModels(env, set, components)
	} else {
		found, err = modelsIn(folder)
	}
	if err != nil {
		return nil, err
	}
	models := []apiModel{}
	for _, m := range found {
		models = append(models, apiModel{ID: m.ID, Mfg: m.Mfg, Name: m.Name, Status: m.Status})
	}
	return json.Marshal(models)
}

func runPorts(env *Env, args []string) int {
	c := clientCmdline(env, "ports")
	if _, code, ok := c.parse(args, 0, 0); !ok {
		return code
	}
	cl, code, ok := c.connect()
	if !ok {
		return code
	}
	data, err := cl.do(http.MethodGet, "/api/ports", nil)
	if errors.As(err, new(errNotRunning)) {
		var ports []string
		if ports, err = serialports.List(); err == nil {
			data, err = json.Marshal(append([]string{}, ports...)) // [] and not null
		}
	}
	var ports []string
	return c.show(cl, data, err, &ports, func() {
		for _, port := range ports {
			fmt.Fprintln(env.Stdout, port)
		}
	})
}

// modelsIn reads the models of the Hamlib in folder, or on the PATH when folder
// is "".
func modelsIn(folder string) ([]hamlib.Model, error) {
	inst, err := hamlib.Find(folder, exec.LookPath)
	var found []hamlib.Model
	if err == nil {
		found, err = inst.Models(context.Background())
	}
	if err != nil {
		return nil, fmt.Errorf("Hamlib cannot be used: %w", err)
	}
	return found, nil
}

// carriedModels reads the models of the carried Hamlibs and puts them together
// as the service does. It unpacks nothing: what is there has to be what patcc
// carries, or nothing of it is run.
func carriedModels(env *Env, set carried.Set, components []carried.Component) ([]hamlib.Model, error) {
	state, err := dirs.State(env.Getenv)
	if err != nil {
		return nil, err
	}
	root := service.CarriedRoot(state)
	unpacked, err := set.Unpacked(root)
	if err != nil {
		return nil, err
	}
	if !unpacked {
		return nil, errors.New(`the carried Hamlib is not unpacked yet: start "patcc http" once`)
	}
	lists := make([]service.ModelList, len(components))
	for i, component := range components {
		models, err := modelsIn(filepath.Join(root, set.ID(), component.ID))
		if err != nil {
			return nil, err
		}
		lists[i] = service.ModelList{Only: component.Models, Models: models}
	}
	// With the stand-ins, as this command lists them.
	return service.MergeModels(lists, true), nil
}
