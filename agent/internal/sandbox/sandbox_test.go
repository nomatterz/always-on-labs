package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
)

func TestSandboxIsMadeWhenNeeded(t *testing.T) {
	api := &fake{}
	s := newPool(api).New("chat", "--x")
	if api.count() != 0 {
		t.Error("made it too early")
	}
	wake(t, s)
	if got := api.awake(); got != 1 {
		t.Errorf("%d are awake, want 1", got)
	}
}

func TestSleepingSandboxWakesAgain(t *testing.T) {
	api := &fake{}
	s := newPool(api).New("chat", "")
	wake(t, s)
	if err := s.Sleep(t.Context()); err != nil {
		t.Fatal(err)
	}
	wake(t, s)
	if got := api.count(); got != 1 {
		t.Errorf("made %d, want 1", got)
	}
}

func TestLostSandboxIsReplaced(t *testing.T) {
	api := &fake{}
	s := newPool(api).New("chat", "")
	wake(t, s)
	api.lose(s.name)
	wake(t, s)
	if got := api.awake(); got != 1 {
		t.Errorf("%d are awake, want 1", got)
	}
}

func TestTidySuspendsWhatNobodyNeeds(t *testing.T) {
	api := &fake{}
	pool := newPool(api)
	s := pool.New("chat", "")
	wake(t, s)
	s.Close()
	pool.Tidy()
	if got := api.awake(); got != 0 {
		t.Errorf("%d are awake, want none", got)
	}
}

func TestTidyLeavesWhatIsInUse(t *testing.T) {
	api := &fake{}
	pool := newPool(api)
	wake(t, pool.New("chat", ""))
	pool.Tidy()
	if got := api.awake(); got != 1 {
		t.Errorf("%d are awake, want 1", got)
	}
}

func TestTidySuspendsThoseFromBeforeRestart(t *testing.T) {
	api := &fake{}
	wake(t, newPool(api).New("chat", ""))
	newPool(api).Tidy() // a new process
	if got := api.awake(); got != 0 {
		t.Errorf("%d are awake, want none", got)
	}
}

func TestTidyKeepsOnlyTheNewest(t *testing.T) {
	api := &fake{}
	pool := newPool(api)
	var names []string
	for range keepUnused + 2 {
		s := pool.New("chat", "")
		wake(t, s)
		names = append(names, s.name)
		s.Close()
	}
	pool.Tidy()
	if got := api.names(); !slices.Equal(got, names[2:]) {
		t.Errorf("got %v, want %v", got, names[2:])
	}
}

func TestSleeperSleepsWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &fake{}
		s := NewSleeper(newPool(api).New("chat", ""), time.Minute)
		use(t, s)
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := api.awake(); got != 0 {
			t.Errorf("%d are awake, want none", got)
		}
	})
}

func TestSleeperStaysAwakeAfterLastUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &fake{}
		s := NewSleeper(newPool(api).New("chat", ""), time.Minute)
		use(t, s)
		time.Sleep(30 * time.Second)
		use(t, s)
		time.Sleep(45 * time.Second)
		synctest.Wait()
		got := api.awake()
		time.Sleep(time.Minute) // let the timers end
		if got != 1 {
			t.Errorf("%d are awake, want 1", got)
		}
	})
}

func TestSleeperStaysAwakeDuringUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := &fake{}
		s := NewSleeper(newPool(api).New("chat", ""), time.Minute)
		if err := s.Use(t.Context()); err != nil { // a long one
			t.Fatal(err)
		}
		use(t, s)
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := api.awake(); got != 1 {
			t.Errorf("%d are awake, want 1", got)
		}
	})
}

func TestHangingSandboxIsReplaced(t *testing.T) {
	api := &fake{}
	s := NewSleeper(newPool(api).New("chat", ""), time.Hour)
	if err := s.Use(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Release(true)
	if err := s.Use(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := api.count(); got != 2 {
		t.Errorf("made %d, want 2", got)
	}
}

const template = `
kind: Task
metadata: {name: any, atespace: default, labels: {version: "1"}}
spec:
  commands: [/agent, --mode=reasoner]
`

func TestTaskGetsArgument(t *testing.T) {
	task, err := newAX(t, template).task("chat-1", "chat", "--lane=x")
	if err != nil || !slices.Equal(task.Spec.Commands, []string{"/agent", "--mode=reasoner", "--lane=x"}) {
		t.Errorf("got %v, %v", task, err)
	}
}

func TestTasksDoNotShareTemplate(t *testing.T) {
	ax := newAX(t, template)
	_, _ = ax.task("chat-1", "chat", "--lane=x")
	if task, err := ax.task("chat-2", "chat", "--lane=y"); err != nil || len(task.Spec.Commands) != 3 {
		t.Errorf("got %v, %v", task, err)
	}
}

func TestUnknownKindHasNoTask(t *testing.T) {
	if _, err := newAX(t, template).task("x-1", "x", ""); err == nil {
		t.Error("got no error")
	}
}

func TestTemplateNeedsAtespace(t *testing.T) {
	if _, err := NewAX("localhost:1", templates(t, "spec: {commands: [/agent]}")); err == nil {
		t.Error("got no error")
	}
}

func newAX(t *testing.T, template string) *AX {
	t.Helper()
	ax, err := NewAX("localhost:1", templates(t, template))
	if err != nil {
		t.Fatal(err)
	}
	return ax
}

func templates(t *testing.T, text string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chat.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newPool(api API) *Pool { return NewPool(api, zerolog.Nop()) }

func wake(t *testing.T, s *Sandbox) {
	t.Helper()
	if err := s.Wake(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func use(t *testing.T, s *Sleeper) {
	t.Helper()
	if err := s.Use(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Release(false)
}

// fake is an API with sandboxes that do nothing.
type fake struct {
	mu   sync.Mutex
	made int
	all  []Info
}

func (f *fake) index(name string) int {
	return slices.IndexFunc(f.all, func(i Info) bool { return i.Name == name })
}

func (f *fake) lose(name string) { _ = f.Delete(context.Background(), name) }

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.made
}

func (f *fake) awake() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.all {
		if i.Awake {
			n++
		}
	}
	return n
}

func (f *fake) names() (names []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range f.all {
		names = append(names, i.Name)
	}
	return names
}

func (f *fake) Create(_ context.Context, name, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.made++
	f.all = append(f.all, Info{Name: name, Created: time.Unix(int64(f.made), 0)})
	return nil
}

func (f *fake) set(name string, awake bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.index(name)
	if i < 0 {
		return errors.New("there is no " + name)
	}
	f.all[i].Awake = awake
	return nil
}

func (f *fake) Resume(_ context.Context, name string) error  { return f.set(name, true) }
func (f *fake) Suspend(_ context.Context, name string) error { return f.set(name, false) }

func (f *fake) Delete(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.index(name); i >= 0 {
		f.all = slices.Delete(f.all, i, i+1)
	}
	return nil
}

func (f *fake) List(context.Context) ([]Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.all), nil
}
