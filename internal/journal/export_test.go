package journal

// BlockEnds rend le dernier numéro que chaque bloc dit couvrir.
func BlockEnds(l Log) (ends []uint64) {
	c := l.Blocks.Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		h, _, err := readHeader(v)
		if err != nil {
			panic(err)
		}
		ends = append(ends, h.last)
	}
	return ends
}
