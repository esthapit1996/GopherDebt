package santa

import (
	crand "crypto/rand"
	"errors"
	"math/rand/v2"
)

// MinParticipants is the smallest circle where nobody simply swaps gifts with one other person
const MinParticipants = 3

// MaxParticipants keeps one send (one email each) well inside a request's time
const MaxParticipants = 30

// max_draw_attempts bounds the redraws when banned pairs rule a circle out. With 6 people and last
// year's 6 pairs banned, about 1 circle in 4 is valid, so this only runs out when no valid circle exists.
const max_draw_attempts = 10_000

var (
	ErrTooFew      = errors.New("too few participants")
	ErrTooMany     = errors.New("too many participants")
	ErrNoValidDraw = errors.New("no draw avoids the banned pairs")
)

// Pair is one giver → receiver link, by participant index
type Pair struct {
	Giver, Receiver int
}

// Draw links n participants in one random circle: each gives to the next, the last to the first.
// One circle means nobody draws themselves and no two people just swap gifts. A circle that uses a
// banned pair (e.g. one from last year) is thrown away and drawn again.
// Returns receivers, where receivers[giver] is the giver's receiver.
func Draw(n int, banned map[Pair]bool, rng *rand.Rand) ([]int, error) {
	if n < MinParticipants {
		return nil, ErrTooFew
	}
	if n > MaxParticipants {
		return nil, ErrTooMany
	}
	order := make([]int, n)
	receivers := make([]int, n)
	for attempt := 0; attempt < max_draw_attempts; attempt++ {
		for i := range order {
			order[i] = i
		}
		rng.Shuffle(n, func(i, j int) { order[i], order[j] = order[j], order[i] })
		valid := true
		for i, giver := range order {
			receiver := order[(i+1)%n]
			if banned[Pair{giver, receiver}] {
				valid = false
				break
			}
			receivers[giver] = receiver
		}
		if valid {
			return receivers, nil
		}
	}
	return nil, ErrNoValidDraw
}

// NewRand returns a generator seeded from the OS's secure randomness, so draws can't be predicted
func NewRand() *rand.Rand {
	var seed [32]byte
	crand.Read(seed[:]) // never fails: the runtime crashes rather than return weak randomness
	return rand.New(rand.NewChaCha8(seed))
}
