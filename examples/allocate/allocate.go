package allocate

// Allocate возвращает расход после принятия или отклонения заявки.
//
//proof:requires used >= 0
//proof:requires limit >= used
//proof:requires amount >= 0
//proof:ensures result <= limit
//proof:ensures result >= used
//proof:ensures amount > limit-used || result == used+amount
//proof:ensures amount <= limit-used || result == used
func Allocate(used, limit, amount int) (result int) {
	if amount > limit-used {
		return used
	}

	return used + amount
}
