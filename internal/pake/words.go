package pake

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// words are short, easy to say, and hard to mishear for each other. There are 256, so two of them hold 16 bits.
var words = strings.Fields(`
acorn amber anchor apple apron arrow atlas autumn bacon badge bagel bamboo banjo barley basil beacon
beaver biscuit bishop blanket blossom bonfire border bottle bramble breeze bridge bronze bubble bucket butter button
cabin cactus camel candle canyon carbon carpet castle cedar cello cherry chimney cinder circus citrus clover
cobalt cobra coffee comet copper coral cotton cousin crater crayon cricket crimson crystal curtain cushion cypress
dagger dahlia daisy dancer dapple denim desert diamond dolphin donkey dragon drummer eagle easel echo ember
engine falcon fennel ferry fiddle filter finch flannel flute forest fossil fountain fox frost galaxy garden
garlic gecko ginger glacier goblet granite gravel guitar hammer harbor harvest hazel hedge helmet heron hollow
honey hornet husky igloo indigo island ivory jacket jaguar jasmine jelly jigsaw jungle juniper kernel kettle
kitten koala ladder lagoon lantern lemon lentil lily lizard lobster locket lotus lunar magnet mango maple
marble meadow melon meteor mirror mitten monsoon moss muffin mustard napkin nectar needle nickel nutmeg oasis
ocean olive onion orbit orchid otter oyster paddle panda paper parade parrot peach peanut pebble pepper
piano pickle pigeon pillow pine pirate planet plum pocket pollen pony poppy potato prism pumpkin puzzle
quartz quill rabbit radish raven ribbon river robin rocket rose saddle saffron sailor salmon sandal satin
scarf shadow shovel silver sketch snow socket spider spruce squid stable summer sunset syrup tango teapot
temple thistle thunder ticket tiger timber toast topaz tulip tundra turnip turtle umbrella vanilla velvet violet
walnut walrus willow window winter wizard yellow zebra zephyr zigzag zinnia domino pastel ripple sparrow tofu
`)

// NewCode makes a code such as "42-amber-otter". The number finds the sender; the words are the secret.
func NewCode() (string, int, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(999))
	if err != nil {
		return "", 0, err
	}
	var w [2]string
	for i := range w {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
		if err != nil {
			return "", 0, err
		}
		w[i] = words[k.Int64()]
	}
	plate := int(n.Int64()) + 1
	return fmt.Sprintf("%d-%s-%s", plate, w[0], w[1]), plate, nil
}

var shape = regexp.MustCompile(`^(\d{1,3})-([a-z]+)-([a-z]+)$`)

// Tidy reads a code however it was typed: "42 Amber otter" is "42-amber-otter".
func Tidy(s string) (string, int, error) {
	t := strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' }), "-")
	m := shape.FindStringSubmatch(t)
	if m == nil {
		return "", 0, errors.New("a code is a number and two words, like 42-amber-otter")
	}
	n, _ := strconv.Atoi(m[1])
	return fmt.Sprintf("%d-%s-%s", n, m[2], m[3]), n, nil
}
