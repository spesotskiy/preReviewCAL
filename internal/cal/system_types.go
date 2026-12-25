package cal

import "strings"

// This file is the NAV 2017 catalog of built-in methods on system types,
// system qualifiers (the identifier before '::'), implicit global variables,
// and standard platform trigger events. It complements builtins.go, which
// holds the older smaller BuiltinMethodsByType table used by CAL020/CAL033:
// the catalog below is intentionally broader so a future pre-compiler does
// not produce false positives on a standard NAV 2017 application database.

// systemTypeMethods maps a normalized (UPPERCASE) system type name to its
// built-in method names (UPPERCASE). "Record" is handled separately via
// IsRecordMethod, which delegates to the full AllRecordMethods table.
var systemTypeMethods = map[string]map[string]bool{
	"CODEUNIT":          methodSet("RUN"),
	"PAGE":              methodSet("RUN", "RUNMODAL", "SETTABLEVIEW", "SETRECORD", "GETRECORD", "LOOKUPMODE", "EDITABLE", "UPDATE", "CLOSE", "CAPTION", "OBJECTID", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD", "SAVEASXML"),
	"FORM":              methodSet("RUN", "RUNMODAL", "SETTABLEVIEW", "SETRECORD", "GETRECORD", "LOOKUPMODE", "EDITABLE", "UPDATE", "CLOSE", "CAPTION", "OBJECTID", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD", "SAVEASXML"),
	"CURRPAGE":          methodSet("UPDATE", "SAVERECORD", "SETSELECTIONFILTER", "CLOSE", "CAPTION", "EDITABLE", "LOOKUPMODE", "UPDATECONTROLS", "ACTIVATE", "OBJECTID", "PREVIEW"),
	"REPORT":            methodSet("RUN", "RUNMODAL", "RUNREQUESTPAGE", "SETTABLEVIEW", "USEREQUESTPAGE", "PREVIEW", "SAVEASHTML", "SAVEASXML", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD", "PRINTONLYIFDETAIL", "RDLCLAYOUT", "WORDLAYOUT", "OBJECTID", "CAPTION"),
	"CURRREPORT":        methodSet("SKIP", "BREAK", "QUIT", "PREVIEW", "PAGENO", "USEREQUESTPAGE", "LANGUAGE", "OBJECTID", "SHOWOUTPUT", "NEWPAGE", "NEWPAGEPERRECORD", "CREATETOTALS", "TOTALSCAUSEDBY", "PAPERFORMAT", "PRINTONLYIFDETAIL"),
	"XMLPORT":           methodSet("IMPORT", "EXPORT", "RUN", "SETTABLEVIEW", "SETDESTINATION", "SETSOURCE", "FILENAME", "IMPORTFILE", "EXPORTFILE", "USEREQUESTPAGE", "OBJECTID", "CAPTION", "CURRXMLPORT"),
	"PORT":              methodSet("IMPORT", "EXPORT", "RUN", "SETTABLEVIEW", "SETDESTINATION", "SETSOURCE", "FILENAME", "IMPORTFILE", "EXPORTFILE", "USEREQUESTPAGE", "OBJECTID", "CAPTION", "CURRXMLPORT"),
	"CURRXMLPORT":       methodSet("SKIP", "BREAK", "QUIT", "FILENAME", "IMPORTFILE", "EXPORTFILE", "OBJECTID", "TEXTENCODING", "FIELDVALIDATE", "DATASETNAMESPACES"),
	"QUERY":             methodSet("OPEN", "READ", "CLOSE", "SETFILTER", "SETRANGE", "GETFILTER", "GETFILTERS", "TOPNUMBEROFROWS", "SAVEASXML", "SAVEASCSV", "OBJECTID", "CAPTION"),
	"FILE":              methodSet("OPEN", "CREATE", "CLOSE", "READ", "WRITE", "SEEK", "TRUNC", "LEN", "POS", "TEXTMODE", "WRITEMODE", "QUERYREPLACE", "CREATEINSTREAM", "CREATEOUTSTREAM", "CREATETEMPFILE", "NAME", "ERASE", "EXISTS", "COPY", "RENAME", "UPLOAD", "DOWNLOAD", "UPLOADINTOSTREAM", "DOWNLOADFROMSTREAM"),
	"INSTREAM":          methodSet("READ", "READTEXT", "EOS", "RESETPOSITION"),
	"OUTSTREAM":         methodSet("WRITE", "WRITETEXT"),
	"DIALOG":            methodSet("OPEN", "UPDATE", "CLOSE", "INPUT"),
	"BIGTEXT":           methodSet("ADDTEXT", "GETSUBTEXT", "LENGTH", "TEXTPOS", "READ", "WRITE"),
	"TEXTBUFFER":        methodSet("ADDTEXT", "GETSUBTEXT", "LENGTH", "TEXTPOS", "READ", "WRITE"),
	"RECORDREF":         methodSet("OPEN", "CLOSE", "CAPTION", "NAME", "NUMBER", "CURRENTCOMPANY", "CHANGECOMPANY", "RECORDPOSITION", "GETPOSITION", "SETPOSITION", "GETVIEW", "SETVIEW", "RECORDID", "GET", "FIND", "FINDSET", "FINDFIRST", "FINDLAST", "NEXT", "COUNT", "COUNTAPPROX", "ISEMPTY", "INSERT", "MODIFY", "MODIFYALL", "DELETE", "DELETEALL", "INIT", "RESET", "CLEAR", "SETRECFILTER", "GETTABLE", "SETTABLE", "DUPLICATE", "FIELD", "FIELDINDEX", "FIELDCOUNT", "FIELDEXIST", "KEYINDEX", "KEYCOUNT", "CURRENTKEYINDEX", "CURRENTKEY", "ASCENDING", "FILTERGROUP", "GETFILTERS", "HASFILTER", "LOCKTABLE", "MARKEDONLY", "SECURITYFILTERING", "ADDLINK", "COPYLINKS", "DELETELINK", "DELETELINKS", "HASLINKS", "ISTEMPORARY", "READPERMISSION", "WRITEPERMISSION", "WRITE", "READ"),
	"FIELDREF":          methodSet("VALUE", "NAME", "CAPTION", "NUMBER", "TYPE", "LENGTH", "CLASS", "ACTIVE", "RELATION", "OPTIONCAPTION", "OPTIONSTRING", "OPTIONMEMBERS", "CALCFIELD", "SETFILTER", "SETRANGE", "GETFILTER", "GETRANGEMIN", "GETRANGEMAX", "VALIDATE", "TESTFIELD", "RECORD", "GETENUMVALUENAME", "GETENUMVALUECAPTION"),
	"KEYREF":            methodSet("ACTIVE", "KEY", "FIELDCOUNT", "FIELDINDEX", "RECORD"),
	"VARIANT":           methodSet("ISRECORD", "ISRECORDREF", "ISRECORDID", "ISCODE", "ISTEXT", "ISINTEGER", "ISDECIMAL", "ISBOOLEAN", "ISDATE", "ISTIME", "ISDATETIME", "ISDURATION", "ISDATEFORMULA", "ISOPTION", "ISCHAR", "ISBYTE", "ISBIGINTEGER", "ISGUID", "ISBINARY", "ISFILE", "ISINSTREAM", "ISOUTSTREAM", "ISBIGTEXT", "ISAUTOMATION", "ISDOTNET", "ISOCX", "ISTABLEFILTER", "ISACTION", "ISTRANSACTIONTYPE", "ISTEXTCONSTANT", "ISFILTERPAGEBUILDER", "ISCODEUNIT", "ISREPORT", "ISXMLPORT", "ISPAGE", "ISQUERY"),
	"TESTPAGE":          methodSet("OPENNEW", "OPENEDIT", "OPENVIEW", "TRAP", "CLOSE", "OK", "CANCEL", "YES", "NO", "FIRST", "LAST", "NEXT", "PREVIOUS", "NEW", "EXPAND", "FILTER", "GOTOKEY", "GOTORECORD", "CAPTION", "EDITABLE", "SAVEASXML", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD"),
	"TESTREQUESTPAGE":   methodSet("OPENNEW", "OPENEDIT", "OPENVIEW", "TRAP", "CLOSE", "OK", "CANCEL", "YES", "NO", "FIRST", "LAST", "NEXT", "PREVIOUS", "NEW", "EXPAND", "FILTER", "GOTOKEY", "GOTORECORD", "CAPTION", "EDITABLE", "SAVEASXML", "SAVEASPDF", "SAVEASEXCEL", "SAVEASWORD"),
	"FILTERPAGEBUILDER": methodSet("ADDRECORD", "ADDTABLE", "ADDFIELD", "ADDFIELDNO", "GETVIEW", "SETVIEW", "RUNMODAL", "PAGECAPTION", "NAME", "COUNT", "ADDFILTER"),
	"BLOB":              methodSet("HASVALUE", "CREATEINSTREAM", "CREATEOUTSTREAM", "IMPORT", "EXPORT"),
	"MEDIA":             methodSet("IMPORTFILE", "IMPORTSTREAM", "EXPORTFILE", "EXPORTSTREAM", "HASVALUE", "MEDIAID", "COUNT", "ITEM", "INSERT", "REMOVE"),
	"MEDIASET":          methodSet("IMPORTFILE", "IMPORTSTREAM", "EXPORTFILE", "EXPORTSTREAM", "HASVALUE", "MEDIAID", "COUNT", "ITEM", "INSERT", "REMOVE"),
	"NOTIFICATION":      methodSet("ID", "MESSAGE", "SCOPE", "SEND", "RECALL", "ADDACTION", "SETDATA", "GETDATA", "HASDATA"),
	"SESSIONSETTINGS":   methodSet("INIT", "REQUESTSESSIONUPDATE", "COMPANY", "LANGUAGEID", "LOCALEID", "PROFILEID", "TIMEZONE", "PROFILEAPPID", "PROFILESYSTEMSCOPE"),
}

// systemMethodReturnTypes maps "TYPE|METHOD" (both UPPERCASE) to the
// canonical C/AL base type returned by unambiguous system methods.
// Methods absent from this table are void or their return type depends on
// arguments/context, so SystemMethodReturnType reports "" for them.
var systemMethodReturnTypes = map[string]string{
	"CODEUNIT|RUN":                  "Boolean",
	"PAGE|RUN":                      "Boolean",
	"PAGE|RUNMODAL":                 "Action",
	"PAGE|CAPTION":                  "Text",
	"PAGE|OBJECTID":                 "Text",
	"PAGE|EDITABLE":                 "Boolean",
	"PAGE|LOOKUPMODE":               "Boolean",
	"PAGE|SAVERECORD":               "Boolean",
	"PAGE|SAVEASPDF":                "Boolean",
	"PAGE|SAVEASEXCEL":              "Boolean",
	"PAGE|SAVEASWORD":               "Boolean",
	"PAGE|SAVEASXML":                "Boolean",
	"FORM|RUN":                      "Boolean",
	"FORM|RUNMODAL":                 "Action",
	"FORM|CAPTION":                  "Text",
	"FORM|OBJECTID":                 "Text",
	"FORM|EDITABLE":                 "Boolean",
	"FORM|LOOKUPMODE":               "Boolean",
	"FORM|SAVERECORD":               "Boolean",
	"FORM|SAVEASPDF":                "Boolean",
	"FORM|SAVEASEXCEL":              "Boolean",
	"FORM|SAVEASWORD":               "Boolean",
	"FORM|SAVEASXML":                "Boolean",
	"CURRPAGE|SAVERECORD":           "Boolean",
	"CURRPAGE|CAPTION":              "Text",
	"CURRPAGE|OBJECTID":             "Text",
	"CURRPAGE|EDITABLE":             "Boolean",
	"CURRPAGE|LOOKUPMODE":           "Boolean",
	"CURRPAGE|PREVIEW":              "Boolean",
	"REPORT|RUN":                    "Boolean",
	"REPORT|RUNMODAL":               "Boolean",
	"REPORT|RUNREQUESTPAGE":         "Text",
	"REPORT|USEREQUESTPAGE":         "Boolean",
	"REPORT|PREVIEW":                "Boolean",
	"REPORT|OBJECTID":               "Text",
	"REPORT|CAPTION":                "Text",
	"REPORT|SAVEASHTML":             "Boolean",
	"REPORT|SAVEASPDF":              "Boolean",
	"REPORT|SAVEASEXCEL":            "Boolean",
	"REPORT|SAVEASWORD":             "Boolean",
	"REPORT|SAVEASXML":              "Boolean",
	"CURRREPORT|PREVIEW":            "Boolean",
	"CURRREPORT|PAGENO":             "Integer",
	"CURRREPORT|USEREQUESTPAGE":     "Boolean",
	"CURRREPORT|LANGUAGE":           "Integer",
	"CURRREPORT|OBJECTID":           "Text",
	"CURRREPORT|SHOWOUTPUT":         "Boolean",
	"CURRREPORT|PRINTONLYIFDETAIL":  "Boolean",
	"XMLPORT|RUN":                   "Boolean",
	"XMLPORT|IMPORT":                "Boolean",
	"XMLPORT|EXPORT":                "Boolean",
	"XMLPORT|FILENAME":              "Text",
	"XMLPORT|OBJECTID":              "Text",
	"XMLPORT|CAPTION":               "Text",
	"PORT|RUN":                      "Boolean",
	"PORT|IMPORT":                   "Boolean",
	"PORT|EXPORT":                   "Boolean",
	"PORT|FILENAME":                 "Text",
	"PORT|OBJECTID":                 "Text",
	"PORT|CAPTION":                  "Text",
	"CURRXMLPORT|FILENAME":          "Text",
	"CURRXMLPORT|OBJECTID":          "Text",
	"CURRXMLPORT|TEXTENCODING":      "Text",
	"QUERY|READ":                    "Boolean",
	"QUERY|GETFILTER":               "Text",
	"QUERY|GETFILTERS":              "Text",
	"QUERY|OBJECTID":                "Text",
	"QUERY|CAPTION":                 "Text",
	"QUERY|TOPNUMBEROFROWS":         "Integer",
	"QUERY|SAVEASXML":               "Boolean",
	"QUERY|SAVEASCSV":               "Boolean",
	"FILE|OPEN":                     "Boolean",
	"FILE|CREATE":                   "Boolean",
	"FILE|READ":                     "Integer",
	"FILE|WRITE":                    "Integer",
	"FILE|SEEK":                     "Boolean",
	"FILE|LEN":                      "Integer",
	"FILE|POS":                      "Integer",
	"FILE|CREATEINSTREAM":           "InStream",
	"FILE|CREATEOUTSTREAM":          "OutStream",
	"FILE|CREATETEMPFILE":           "Boolean",
	"FILE|NAME":                     "Text",
	"FILE|ERASE":                    "Boolean",
	"FILE|EXISTS":                   "Boolean",
	"FILE|COPY":                     "Boolean",
	"FILE|RENAME":                   "Boolean",
	"FILE|UPLOAD":                   "Boolean",
	"FILE|DOWNLOAD":                 "Boolean",
	"FILE|UPLOADINTOSTREAM":         "Boolean",
	"FILE|DOWNLOADFROMSTREAM":       "Boolean",
	"INSTREAM|EOS":                  "Boolean",
	"INSTREAM|READ":                 "Integer",
	"INSTREAM|READTEXT":             "Integer",
	"OUTSTREAM|WRITE":               "Integer",
	"DIALOG|INPUT":                  "Boolean",
	"BIGTEXT|LENGTH":                "Integer",
	"BIGTEXT|TEXTPOS":               "Integer",
	"BIGTEXT|GETSUBTEXT":            "Text",
	"TEXTBUFFER|LENGTH":             "Integer",
	"TEXTBUFFER|TEXTPOS":            "Integer",
	"TEXTBUFFER|GETSUBTEXT":         "Text",
	"RECORD|FIND":                   "Boolean",
	"RECORD|FINDFIRST":              "Boolean",
	"RECORD|FINDLAST":               "Boolean",
	"RECORD|FINDSET":                "Boolean",
	"RECORD|GET":                    "Boolean",
	"RECORD|ISEMPTY":                "Boolean",
	"RECORD|COUNT":                  "Integer",
	"RECORD|COUNTAPPROX":            "Integer",
	"RECORD|NEXT":                   "Integer",
	"RECORD|CURRENTKEY":             "Text",
	"RECORD|GETVIEW":                "Text",
	"RECORD|RECORDID":               "RecordID",
	"RECORD|TABLENAME":              "Text",
	"RECORD|TABLECAPTION":           "Text",
	"RECORD|HASFILTER":              "Boolean",
	"RECORD|FILTERGROUP":            "Integer",
	"RECORD|FIELDNO":                "Integer",
	"RECORD|ISTEMPORARY":            "Boolean",
	"RECORD|READPERMISSION":         "Boolean",
	"RECORD|WRITEPERMISSION":        "Boolean",
	"RECORDREF|CAPTION":             "Text",
	"RECORDREF|NAME":                "Text",
	"RECORDREF|NUMBER":              "Integer",
	"RECORDREF|RECORDID":            "RecordID",
	"RECORDREF|GET":                 "Boolean",
	"RECORDREF|FIND":                "Boolean",
	"RECORDREF|FINDFIRST":           "Boolean",
	"RECORDREF|FINDLAST":            "Boolean",
	"RECORDREF|FINDSET":             "Boolean",
	"RECORDREF|NEXT":                "Integer",
	"RECORDREF|COUNT":               "Integer",
	"RECORDREF|COUNTAPPROX":         "Integer",
	"RECORDREF|ISEMPTY":             "Boolean",
	"RECORDREF|GETPOSITION":         "Text",
	"RECORDREF|GETVIEW":             "Text",
	"RECORDREF|FIELD":               "FieldRef",
	"RECORDREF|FIELDINDEX":          "FieldRef",
	"RECORDREF|FIELDCOUNT":          "Integer",
	"RECORDREF|FIELDEXIST":          "Boolean",
	"RECORDREF|KEYINDEX":            "KeyRef",
	"RECORDREF|KEYCOUNT":            "Integer",
	"RECORDREF|CURRENTKEYINDEX":     "Integer",
	"RECORDREF|CURRENTKEY":          "Text",
	"RECORDREF|FILTERGROUP":         "Integer",
	"RECORDREF|HASFILTER":           "Boolean",
	"RECORDREF|HASLINKS":            "Boolean",
	"RECORDREF|ISTEMPORARY":         "Boolean",
	"RECORDREF|READPERMISSION":      "Boolean",
	"RECORDREF|WRITEPERMISSION":     "Boolean",
	"FIELDREF|NAME":                 "Text",
	"FIELDREF|CAPTION":              "Text",
	"FIELDREF|NUMBER":               "Integer",
	"FIELDREF|LENGTH":               "Integer",
	"FIELDREF|TYPE":                 "Text",
	"FIELDREF|CLASS":                "Text",
	"FIELDREF|ACTIVE":               "Boolean",
	"FIELDREF|VALUE":                "Variant",
	"FIELDREF|OPTIONCAPTION":        "Text",
	"FIELDREF|OPTIONSTRING":         "Text",
	"FIELDREF|OPTIONMEMBERS":        "Text",
	"FIELDREF|GETFILTER":            "Text",
	"FIELDREF|GETRANGEMIN":          "Text",
	"FIELDREF|GETRANGEMAX":          "Text",
	"FIELDREF|RECORD":               "RecordRef",
	"FIELDREF|GETENUMVALUENAME":     "Text",
	"FIELDREF|GETENUMVALUECAPTION":  "Text",
	"KEYREF|ACTIVE":                 "Boolean",
	"KEYREF|FIELDCOUNT":             "Integer",
	"KEYREF|FIELDINDEX":             "FieldRef",
	"KEYREF|RECORD":                 "RecordRef",
	"TESTPAGE|CAPTION":              "Text",
	"TESTPAGE|EDITABLE":             "Boolean",
	"TESTPAGE|NEXT":                 "Boolean",
	"TESTPAGE|PREVIOUS":             "Boolean",
	"TESTPAGE|FIRST":                "Boolean",
	"TESTPAGE|LAST":                 "Boolean",
	"TESTREQUESTPAGE|CAPTION":       "Text",
	"TESTREQUESTPAGE|EDITABLE":      "Boolean",
	"TESTREQUESTPAGE|NEXT":          "Boolean",
	"TESTREQUESTPAGE|PREVIOUS":      "Boolean",
	"TESTREQUESTPAGE|FIRST":         "Boolean",
	"TESTREQUESTPAGE|LAST":          "Boolean",
	"FILTERPAGEBUILDER|GETVIEW":     "Text",
	"FILTERPAGEBUILDER|RUNMODAL":    "Boolean",
	"FILTERPAGEBUILDER|PAGECAPTION": "Text",
	"FILTERPAGEBUILDER|COUNT":       "Integer",
	"BLOB|HASVALUE":                 "Boolean",
	"BLOB|CREATEINSTREAM":           "InStream",
	"BLOB|CREATEOUTSTREAM":          "OutStream",
	"MEDIA|HASVALUE":                "Boolean",
	"MEDIA|MEDIAID":                 "Guid",
	"MEDIA|COUNT":                   "Integer",
	"MEDIASET|HASVALUE":             "Boolean",
	"MEDIASET|MEDIAID":              "Guid",
	"MEDIASET|COUNT":                "Integer",
	"NOTIFICATION|ID":               "Guid",
	"NOTIFICATION|MESSAGE":          "Text",
	"NOTIFICATION|HASDATA":          "Boolean",
	"SESSIONSETTINGS|COMPANY":       "Text",
	"SESSIONSETTINGS|LANGUAGEID":    "Integer",
	"SESSIONSETTINGS|LOCALEID":      "Integer",
	"SESSIONSETTINGS|PROFILEAPPID":  "Guid",
}

// init adds the Variant IS* predicates, which are all Boolean-returning,
// so every entry does not need to be spelled out above.
func init() {
	for m := range systemTypeMethods["VARIANT"] {
		systemMethodReturnTypes["VARIANT|"+m] = "Boolean"
	}
	// Record aliases share the Record return types.
	for k, v := range systemMethodReturnTypes {
		if strings.HasPrefix(k, "RECORD|") {
			systemMethodReturnTypes["REC|"+strings.TrimPrefix(k, "RECORD|")] = v
			systemMethodReturnTypes["XREC|"+strings.TrimPrefix(k, "RECORD|")] = v
		}
	}
}

// normalizeName trims surrounding whitespace and upper-cases s.
func normalizeName(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// IsSystemTypeMethod reports whether method is a built-in NAV 2017 method
// of the system type baseType. Both arguments are case-insensitive and may
// contain surrounding whitespace; empty input never matches.
func IsSystemTypeMethod(baseType, method string) bool {
	base := normalizeName(baseType)
	m := normalizeName(method)
	if base == "" || m == "" {
		return false
	}
	if base == "RECORD" || base == "REC" || base == "XREC" {
		return IsRecordMethod(m)
	}
	methods, ok := systemTypeMethods[base]
	if !ok {
		return false
	}
	return methods[m]
}

// SystemMethodReturnType returns the canonical C/AL base type returned by
// an unambiguous system method, or "" when the method is void or its return
// type is not fixed. Unknown types/methods also return "".
func SystemMethodReturnType(baseType, method string) string {
	base := normalizeName(baseType)
	m := normalizeName(method)
	if base == "" || m == "" {
		return ""
	}
	if !IsSystemTypeMethod(base, m) {
		return ""
	}
	return systemMethodReturnTypes[base+"|"+m]
}

// systemQualifiers are the NAV 2017 system option/enum type names that may
// appear before '::' without referring to a user variable.
var systemQualifiers = methodSet(
	"DATABASE", "CODEUNIT", "PAGE", "FORM", "REPORT", "XMLPORT", "PORT",
	"QUERY", "TABLE", "TEXTENCODING", "TRANSACTIONTYPE", "CLIENTTYPE",
	"EXECUTIONMODE", "REPORTFORMAT", "OBJECTTYPE", "DATACLASSIFICATION",
	"TABLECONNECTIONTYPE", "SECURITYFILTER", "ACTION", "TESTPERMISSIONS",
	"FIELDCLASS", "FIELDTYPE", "NOTIFICATIONSCOPE", "DEFAULTLAYOUT",
	"TESTACTION", "VERBOSITY", "ERRORLEVEL", "DATASCOPES",
	"GLOBALTRIGGERMANAGEMENT",
)

// IsSystemQualifier reports whether name is a NAV 2017 system qualifier
// (the identifier before '::'). Case-insensitive; empty input is false.
func IsSystemQualifier(name string) bool {
	n := normalizeName(name)
	if n == "" {
		return false
	}
	return systemQualifiers[n]
}

// IsImplicitGlobalVar reports the base type of an implicit global variable
// available inside an object of type objectType (case-insensitive).
// unitName is accepted for call-site symmetry and currently unused because
// these globals are available throughout the whole object.
func IsImplicitGlobalVar(objectType, unitName, ident string) (baseType string, ok bool) {
	_ = unitName
	obj := normalizeName(objectType)
	id := normalizeName(ident)
	if obj == "" || id == "" {
		return "", false
	}
	switch id {
	case "CURRFIELDNO":
		if obj == "TABLE" {
			return "Integer", true
		}
	case "REQUESTOPTIONSPAGE":
		if obj == "REPORT" || obj == "XMLPORT" {
			return "Page", true
		}
	case "CURRPAGE":
		if obj == "PAGE" {
			return "CurrPage", true
		}
	case "CURRREPORT":
		if obj == "REPORT" {
			return "CurrReport", true
		}
	case "CURRXMLPORT":
		if obj == "XMLPORT" {
			return "CurrXMLport", true
		}
	}
	return "", false
}

// standardTriggerEvents maps a normalized object type ("TABLE" covering
// both Table and Database objects) to platform trigger event names.
var standardTriggerEvents = map[string]map[string]bool{
	"TABLE": methodSet(
		"ONBEFOREINSERTEVENT", "ONAFTERINSERTEVENT",
		"ONBEFOREMODIFYEVENT", "ONAFTERMODIFYEVENT",
		"ONBEFOREDELETEEVENT", "ONAFTERDELETEEVENT",
		"ONBEFORERENAMEEVENT", "ONAFTERRENAMEEVENT",
		"ONBEFOREVALIDATEEVENT", "ONAFTERVALIDATEEVENT",
	),
	"PAGE": methodSet(
		"ONOPENPAGEEVENT", "ONCLOSEPAGEEVENT",
		"ONAFTERGETRECORDEVENT", "ONAFTERGETCURRRECORDEVENT",
		"ONNEWRECORDEVENT", "ONINSERTRECORDEVENT",
		"ONMODIFYRECORDEVENT", "ONDELETERECORDEVENT",
		"ONQUERYCLOSEPAGEEVENT", "ONBEFOREACTIONEVENT",
		"ONAFTERACTIONEVENT", "ONBEFOREVALIDATEEVENT",
		"ONAFTERVALIDATEEVENT",
	),
}

// IsStandardTriggerEvent reports whether eventName is a standard NAV 2017
// platform trigger event for objectType. Case-insensitive; "Database" is
// treated like "Table".
func IsStandardTriggerEvent(objectType, eventName string) bool {
	obj := normalizeName(objectType)
	ev := normalizeName(eventName)
	if obj == "" || ev == "" {
		return false
	}
	if obj == "DATABASE" {
		obj = "TABLE"
	}
	events, ok := standardTriggerEvents[obj]
	if !ok {
		return false
	}
	return events[ev]
}
