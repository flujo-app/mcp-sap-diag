package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// firstA4HExportXML is the virtual GUI 7.40 frontend state for the observed
// first A4H Control Framework call. It describes two controls and a fixed
// 1809x1080 screen profile. These are frontend choices, not SAP server data.
// Other call layouts and frontend profiles need their own execution model.
const firstA4HExportXML = `<?xml version="1.0" encoding="sap*"?><DATAMANAGER> <CONTROLS>  <CONTROL SHELLID ="101">   <PROPERTY VALUE ="0" NAME ="120"/>   <PROPERTY VALUE ="0" NAME ="300"/>  </CONTROL>  <CONTROL SHELLID ="105">   <PROPERTY VALUE ="" NAME ="ABAPSelNodeKey"/>   <PROPERTY VALUE ="Favo" NAME ="TopNodeKey"/>  </CONTROL> </CONTROLS> <COPY id="copy">  <GUI id="gui">   <METRICS id="metrics" X1 ="7" X0 ="377" X3 ="1809" X2 ="7" Y2 ="22" Y3 ="1080" Y0 ="377" Y1 ="15"/>  </GUI> </COPY></DATAMANAGER>`

func buildFirstA4HExportXML(request controlRequest) ([]byte, error) {
	if len(request.verbs) != 152 || len(request.valuePool) != 257*controlValueRecordBytes ||
		len(request.resultDescriptor) != 285*controlDescriptorRecordBytes ||
		request.verbs[1].Name != "CreateControl" ||
		request.verbs[8].Name != "CreateControl" ||
		request.verbs[27].Name != "CreateControl" ||
		request.verbs[147].Name != "GetGuiServices" {
		return nil, errors.New("first A4H XML policy requires the observed control and GUI-service call layout")
	}
	return []byte(firstA4HExportXML), nil
}

const fourthA4HExportXMLPattern = `<?xml version="1.0" encoding="sap*"?><DATAMANAGER> <CONTROLS>  <CONTROL SHELLID ="115">   <PROPERTY VALUE ="0" NAME ="120"/>   <PROPERTY VALUE ="0" NAME ="300"/>  </CONTROL>  <CONTROL SHELLID ="116">   <PROPERTY VALUE ="1" NAME ="SelPosStartCol"/>   <PROPERTY VALUE ="1" NAME ="FirstVisibleLine"/>   <PROPERTY VALUE ="1" NAME ="LineCount"/>   <PROPERTY VALUE ="1" NAME ="SelPosEndLine"/>   <PROPERTY VALUE ="1" NAME ="LastVisibleLine"/>   <PROPERTY VALUE ="0" NAME ="TextModified"/>   <PROPERTY VALUE ="1" NAME ="SelPosStartLine"/>   <PROPERTY VALUE ="0" NAME ="Version"/>   <PROPERTY VALUE ="1" NAME ="SelPosEndCol"/>  </CONTROL> </CONTROLS> <BLOBS id="blobs">  <REQUEST id="0" URL ="%s"/> </BLOBS></DATAMANAGER>`

func buildFourthA4HExportXML(request controlRequest) ([]byte, error) {
	if len(request.verbs) != 65 || len(request.valuePool) != 164*controlValueRecordBytes ||
		len(request.resultDescriptor) != 143*controlDescriptorRecordBytes {
		return nil, errors.New("fourth A4H XML policy requires the observed editor setup call")
	}
	start := bytes.Index(request.valuePool, []byte("SAPR3://"))
	if start < 0 {
		return nil, errors.New("fourth A4H editor request has no SAPR3 URL")
	}
	end := start
	for end < len(request.valuePool) && request.valuePool[end] > ' ' {
		end++
	}
	url := request.valuePool[start:end]
	if len(url) != 38 || bytes.IndexAny(url, "\"<>&") >= 0 {
		return nil, errors.New("fourth A4H editor request URL differs from the observed safe shape")
	}
	return []byte(fmt.Sprintf(fourthA4HExportXMLPattern, url)), nil
}

func buildSixthA4HExportXML(request controlRequest, source string) ([]byte, error) {
	if !isSixthA4HReportDocumentCall(request) || source == "" {
		return nil, errors.New("sixth A4H XML policy requires the observed editor document call and source")
	}
	lines := strings.Split(strings.TrimRight(source, "\n"), "\n")
	if len(lines) < 1 || len(lines) > 99999 {
		return nil, errors.New("sixth A4H editor line count is outside the supported range")
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="sap*"?><DATAMANAGER> <CONTROLS>  <CONTROL SHELLID ="116">   <PROPERTY VALUE ="%d" NAME ="LineCount"/>  </CONTROL> </CONTROLS></DATAMANAGER>`, len(lines))), nil
}
