package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// workCards are cards as conditions name them (LEG-740): by their ID, or by
// their ticket's key, which is its provider's: two providers may have tickets
// of one key.
type workCards struct {
	byID  map[string]*store.WorkTargetCard
	byKey map[string][]*store.WorkTargetCard
}

// readWorkCards reads the cards of some IDs and ticket keys.
func readWorkCards(ctx context.Context, db *store.Store, names []string) (workCards, error) {
	names = slices.Clone(names)
	for i := range names {
		names[i] = cardName(names[i])
	}
	slices.Sort(names)
	cards, err := db.ListWorkTargetCards(ctx, slices.Compact(names))
	out := workCards{byID: map[string]*store.WorkTargetCard{}, byKey: map[string][]*store.WorkTargetCard{}}
	for i := range cards {
		out.add(&cards[i])
	}
	return out, err
}

func cardName(name string) string { return strings.ToUpper(strings.TrimSpace(name)) }

// add takes in a card, one that is archived after those that are not.
func (c workCards) add(card *store.WorkTargetCard) {
	id := cardName(card.ID)
	if c.byID[id] != nil {
		return // read by its ID and by its key
	}
	c.byID[id] = card
	if key := cardName(card.RemoteID); key != "" {
		c.byKey[key] = append(c.byKey[key], card)
	}
}

// id is the card of an ID, nil for none.
func (c workCards) id(id string) *store.WorkTargetCard { return c.byID[cardName(id)] }

// ticket is the card of a provider's ticket, nil for none.
func (c workCards) ticket(provider, key string) *store.WorkTargetCard {
	for _, card := range c.byKey[cardName(key)] {
		if card.Provider == provider {
			return card
		}
	}
	return nil
}

// named is the card that was typed beside one of a provider's: of that
// provider's ticket, of that ID, or the only one of that key; nil for none.
func (c workCards) named(provider, name string) (*store.WorkTargetCard, error) {
	if card := c.ticket(provider, name); card != nil && provider != "" {
		return card, nil
	}
	if card := c.id(name); card != nil {
		return card, nil
	}
	var found []*store.WorkTargetCard
	for _, card := range c.byKey[cardName(name)] {
		if len(found) == 0 || !card.Archived {
			found = append(found, card)
		}
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("%w: two cards have the ticket %q (%s and %s): name one by its card's ID", ErrConditionInvalid, name, found[0].ID, found[1].ID)
}
