package templates

import (
	"errors"
	"maps"
	"math"
	"strings"
)

func tmplAbs(arg any) any {
	absF := math.Abs(ToFloat64(arg))

	switch arg.(type) {
	case float32, float64:
		return absF
	default:
		return int(absF)
	}
}

func add(args ...any) any {
	if len(args) < 1 {
		return 0
	}

	switch args[0].(type) {
	case float32, float64:
		sumF := float64(0)
		for _, v := range args {
			sumF += ToFloat64(v)
		}
		return sumF
	default:
		sumI := 0
		for _, v := range args {
			sumI += tmplToInt(v)
		}
		return sumI
	}
}

func tmplSub(args ...any) any {
	if len(args) < 1 {
		return 0
	}

	switch args[0].(type) {
	case float32, float64:
		subF := ToFloat64(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}
			subF -= ToFloat64(v)
		}
		return subF
	default:
		subI := tmplToInt(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}
			subI -= tmplToInt(v)
		}
		return subI
	}
}

var mathConstantsMap = map[string]float64{
	//base
	"e":   math.E,
	"pi":  math.Pi,
	"phi": math.Phi,

	// square roots
	"sqrt2":   math.Sqrt2,
	"sqrte":   math.SqrtE,
	"sqrtpi":  math.SqrtPi,
	"sqrtphi": math.SqrtPhi,

	// logarithms
	"ln2":    math.Ln2,
	"log2e":  math.Log2E,
	"ln10":   math.Ln10,
	"log10e": math.Log10E,

	// floating-point limit values
	"maxfloat32":             math.MaxFloat32,
	"smallestnonzerofloat32": math.SmallestNonzeroFloat32,
	"maxfloat64":             math.MaxFloat64,
	"smallestnonzerofloat64": math.SmallestNonzeroFloat64,

	// integer limit values
	"maxint":    math.MaxInt,
	"minint":    math.MinInt,
	"maxint8":   math.MaxInt8,
	"minint8":   math.MinInt8,
	"maxint16":  math.MaxInt16,
	"minint16":  math.MinInt16,
	"maxint32":  math.MaxInt32,
	"minint32":  math.MinInt32,
	"maxint64":  math.MaxInt64,
	"minint64":  math.MinInt64,
	"maxuint":   math.MaxUint,
	"maxuint8":  math.MaxUint8,
	"maxuint16": math.MaxUint16,
	"maxuint32": math.MaxUint32,
	"maxuint64": math.MaxUint64,
}

func tmplMathConstant(arg string) float64 {
	constant := mathConstantsMap[strings.ToLower(arg)]
	if constant == 0 {
		return math.NaN()
	}

	return constant
}

func tmplMult(args ...any) any {
	if len(args) < 1 {
		return 0
	}

	switch args[0].(type) {
	case float32, float64:
		sumF := ToFloat64(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}

			sumF *= ToFloat64(v)
		}
		return sumF
	default:
		sumI := tmplToInt(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}

			sumI *= tmplToInt(v)
		}
		return sumI
	}
}

func tmplDiv(args ...any) (any, error) {
	if len(args) < 1 {
		return 0, nil
	}

	switch args[0].(type) {
	case float32, float64:
		sumF := ToFloat64(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}

			sumF /= ToFloat64(v)
		}
		return sumF, nil
	default:
		sumI := tmplToInt(args[0])
		for i, v := range args {
			if i == 0 {
				continue
			}
			if tmplToInt(v) == 0 {
				return 0, errors.New("integer divide by zero")
			}

			sumI /= tmplToInt(v)
		}
		return sumI, nil
	}
}

func tmplMod(args ...any) float64 {
	if len(args) != 2 {
		return math.NaN()
	}

	return math.Mod(ToFloat64(args[0]), ToFloat64(args[1]))
}

func tmplFDiv(args ...any) any {
	if len(args) < 1 {
		return 0
	}

	sumF := ToFloat64(args[0])
	for i, v := range args {
		if i == 0 {
			continue
		}

		sumF /= ToFloat64(v)
	}

	return sumF
}

func tmplSqrt(arg any) float64 {
	switch arg.(type) {
	case int, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64:
		return math.Sqrt(ToFloat64(arg))
	default:
		return math.Sqrt(-1)
	}
}

func tmplCbrt(arg any) float64 {
	switch arg.(type) {
	case int, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64:
		return math.Cbrt(ToFloat64(arg))
	default:
		return math.NaN()
	}
}

func tmplPow(argX, argY any) float64 {
	var xyValue float64
	var xySlice []float64

	switchSlice := []any{argX, argY}

	for _, v := range switchSlice {
		switch v.(type) {
		case int, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64:
			xyValue = ToFloat64(v)
		default:
			xyValue = math.NaN()
		}
		xySlice = append(xySlice, xyValue)
	}
	return math.Pow(xySlice[0], xySlice[1])
}

func tmplMax(argX, argY any) float64 {
	var xyValue float64
	var xySlice []float64

	switchSlice := []any{argX, argY}

	for _, v := range switchSlice {
		switch v.(type) {
		case int, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64:
			xyValue = ToFloat64(v)
		default:
			xyValue = math.NaN()
		}
		xySlice = append(xySlice, xyValue)
	}
	return math.Max(xySlice[0], xySlice[1])
}

func tmplMin(argX, argY any) float64 {
	var xyValue float64
	var xySlice []float64

	switchSlice := []any{argX, argY}

	for _, v := range switchSlice {
		switch v.(type) {
		case int, int16, int32, int64, uint8, uint16, uint32, uint64, float32, float64:
			xyValue = ToFloat64(v)
		default:
			xyValue = math.NaN()
		}
		xySlice = append(xySlice, xyValue)
	}
	return math.Min(xySlice[0], xySlice[1])
}

/*
tmplLog is a function for templates using (log base of x = logarithm) as return value.
It is using natural logarithm as default to change the base.
*/
func tmplLog(arguments ...any) (float64, error) {
	var x, base, logarithm float64

	x = ToFloat64(arguments[0])

	if len(arguments) < 1 || len(arguments) > 2 {
		return 0, errors.New("wrong number of arguments")
	} else if len(arguments) == 1 {
		base = math.E
	} else {
		base = ToFloat64(arguments[1])
	}
	/*In an exponential function, the base is always defined to be positive,
	but can't be equal to 1. Because of that also x can't be a negative.*/
	if base == 1 || base <= 0 {
		logarithm = math.NaN()
	} else if base == math.E {
		logarithm = math.Log(x)
	} else {
		logarithm = math.Log(x) / math.Log(base)
	}

	return logarithm, nil
}

func tmplRound(args ...any) float64 {
	if len(args) < 1 {
		return 0
	}
	return math.Round(ToFloat64(args[0]))
}

func tmplRoundCeil(args ...any) float64 {
	if len(args) < 1 {
		return 0
	}
	return math.Ceil(ToFloat64(args[0]))
}

func tmplRoundFloor(args ...any) float64 {
	if len(args) < 1 {
		return 0
	}
	return math.Floor(ToFloat64(args[0]))
}

func tmplRoundEven(args ...any) float64 {
	if len(args) < 1 {
		return 0
	}
	return math.RoundToEven(ToFloat64(args[0]))
}

const maxBesselOrder = 1000

var errBesselOrder = errors.New("bessel order out of range")

func numericArg(v any) float64 {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return ToFloat64(v)
	default:
		return math.NaN()
	}
}

func mathUnary(f func(float64) float64) func(any) float64 {
	return func(x any) float64 {
		return f(numericArg(x))
	}
}

func mathBinary(f func(float64, float64) float64) func(any, any) float64 {
	return func(x, y any) float64 {
		return f(numericArg(x), numericArg(y))
	}
}

func besselOrder(n any) (int, error) {
	order := tmplToInt(n)
	if order > maxBesselOrder || order < -maxBesselOrder {
		return 0, errBesselOrder
	}
	return order, nil
}

func tmplJn(n, x any) (float64, error) {
	order, err := besselOrder(n)
	if err != nil {
		return 0, err
	}
	return math.Jn(order, numericArg(x)), nil
}

func tmplYn(n, x any) (float64, error) {
	order, err := besselOrder(n)
	if err != nil {
		return 0, err
	}
	return math.Yn(order, numericArg(x)), nil
}

func tmplIlogb(x any) int {
	return math.Ilogb(numericArg(x))
}

func tmplLdexp(frac, exp any) float64 {
	return math.Ldexp(numericArg(frac), tmplToInt(exp))
}

func tmplFma(x, y, z any) float64 {
	return math.FMA(numericArg(x), numericArg(y), numericArg(z))
}

func tmplFrexp(x any) Slice {
	frac, exp := math.Frexp(numericArg(x))
	return Slice{frac, exp}
}

func tmplModf(x any) Slice {
	integer, frac := math.Modf(numericArg(x))
	return Slice{integer, frac}
}

func tmplLgamma(x any) Slice {
	lgamma, sign := math.Lgamma(numericArg(x))
	return Slice{lgamma, sign}
}

func tmplIsNaN(x any) bool {
	return math.IsNaN(numericArg(x))
}

func tmplIsInf(x any, sign ...any) bool {
	s := 0
	if len(sign) > 0 {
		s = tmplToInt(sign[0])
	}
	return math.IsInf(numericArg(x), s)
}

func tmplSignBit(x any) bool {
	return math.Signbit(numericArg(x))
}

var mathFuncMap = map[string]any{
	"abs":        tmplAbs,
	"add":        add,
	"cbrt":       tmplCbrt,
	"div":        tmplDiv,
	"fdiv":       tmplFDiv,
	"log":        tmplLog,
	"mathConst":  tmplMathConstant,
	"max":        tmplMax,
	"min":        tmplMin,
	"mod":        tmplMod,
	"mult":       tmplMult,
	"pow":        tmplPow,
	"round":      tmplRound,
	"roundCeil":  tmplRoundCeil,
	"roundEven":  tmplRoundEven,
	"roundFloor": tmplRoundFloor,
	"sqrt":       tmplSqrt,
	"sub":        tmplSub,

	"sin":   mathUnary(math.Sin),
	"cos":   mathUnary(math.Cos),
	"tan":   mathUnary(math.Tan),
	"asin":  mathUnary(math.Asin),
	"acos":  mathUnary(math.Acos),
	"atan":  mathUnary(math.Atan),
	"atan2": mathBinary(math.Atan2),

	"sinh":  mathUnary(math.Sinh),
	"cosh":  mathUnary(math.Cosh),
	"tanh":  mathUnary(math.Tanh),
	"asinh": mathUnary(math.Asinh),
	"acosh": mathUnary(math.Acosh),
	"atanh": mathUnary(math.Atanh),

	"exp":   mathUnary(math.Exp),
	"exp2":  mathUnary(math.Exp2),
	"expm1": mathUnary(math.Expm1),
	"log2":  mathUnary(math.Log2),
	"log10": mathUnary(math.Log10),
	"log1p": mathUnary(math.Log1p),
	"logb":  mathUnary(math.Logb),
	"ilogb": tmplIlogb,
	"ldexp": tmplLdexp,
	"frexp": tmplFrexp,

	"trunc":     mathUnary(math.Trunc),
	"modf":      tmplModf,
	"remainder": mathBinary(math.Remainder),
	"dim":       mathBinary(math.Dim),
	"hypot":     mathBinary(math.Hypot),
	"fma":       tmplFma,
	"copySign":  mathBinary(math.Copysign),
	"nextAfter": mathBinary(math.Nextafter),

	"erf":     mathUnary(math.Erf),
	"erfc":    mathUnary(math.Erfc),
	"erfInv":  mathUnary(math.Erfinv),
	"erfcInv": mathUnary(math.Erfcinv),
	"gamma":   mathUnary(math.Gamma),
	"lgamma":  tmplLgamma,

	"j0": mathUnary(math.J0),
	"j1": mathUnary(math.J1),
	"jn": tmplJn,
	"y0": mathUnary(math.Y0),
	"y1": mathUnary(math.Y1),
	"yn": tmplYn,

	"isNaN":   tmplIsNaN,
	"isInf":   tmplIsInf,
	"signBit": tmplSignBit,
}

func init() {
	maps.Copy(StandardFuncMap, mathFuncMap)
}
