package importer

// faultReasons are the refusal sentences of one site for each moneyFault a numeric column can raise.
type faultReasons struct {
	precision, tooLarge, notANumber func() string
}

// refusalOf returns the offender class and reason of fault, which must not be moneyOK.
func refusalOf(fault moneyFault, r faultReasons) (unmappableClass, string) {
	if fault == moneyPrecision {
		return classTransactionPrecision, r.precision()
	}
	if fault == moneyTooLarge {
		return classTooLarge, r.tooLarge()
	}
	return classNotANumber, r.notANumber()
}
