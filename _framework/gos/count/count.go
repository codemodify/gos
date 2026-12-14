package count

import "slices"

// Counted is a name and how many times it was found.
type Counted[T comparable] struct {
	Name  T
	Count int
}

// List holds the counts, the biggest first.
type List[T comparable] []Counted[T]

// Top returns the first n counts, or all of them when there are fewer.
func (thisRef List[T]) Top(n int) List[T] {
	return thisRef[:max(0, min(n, len(thisRef)))]
}

// By counts the items that share a name. Equal counts stay in the order their
// names were first found.
func By[I any, T comparable](items []I, name func(item I) T) List[T] {
	var list List[T]
	positions := map[T]int{}
	for _, item := range items {
		found := name(item)
		position, known := positions[found]
		if !known {
			position = len(list)
			positions[found] = position
			list = append(list, Counted[T]{Name: found})
		}
		list[position].Count++
	}
	slices.SortStableFunc(list, func(a, b Counted[T]) int { return b.Count - a.Count })
	return list
}
