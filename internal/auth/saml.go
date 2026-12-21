package auth

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/google/uuid"
)

const (
	samlProtocolNS  = "urn:oasis:names:tc:SAML:2.0:protocol"
	samlAssertionNS = "urn:oasis:names:tc:SAML:2.0:assertion"
	samlMetadataNS  = "urn:oasis:names:tc:SAML:2.0:metadata"
)

type SAMLIdentity struct {
	Subject       string
	Email         string
	DisplayName   string
	InResponseTo  string
	Issuer        string
	ResponseID    string
	AssertionID   string
	EmailVerified bool
	ExpiresAt     time.Time
}

type SAMLTestResult struct {
	Valid         bool   `json:"valid"`
	IdPEntityID   string `json:"idp_entity_id"`
	IdPSSOURL     string `json:"idp_sso_url"`
	CertSubject   string `json:"cert_subject"`
	CertNotBefore string `json:"cert_not_before"`
	CertNotAfter  string `json:"cert_not_after"`
	Error         string `json:"error,omitempty"`
}

// ParseSAMLIdPMetadata extracts entityID, SingleSignOnService URL, and X.509 certificate PEM from IdP metadata XML.
func ParseSAMLIdPMetadata(metadataXML string) (entityID, ssoURL, certPEM string, err error) {
	root, err := parseXMLTree([]byte(metadataXML))
	if err != nil {
		return "", "", "", fmt.Errorf("parse SAML IdP metadata XML: %w", err)
	}
	entityID = strings.TrimSpace(root.attrValue("entityID"))
	for _, sso := range root.findAll(samlMetadataNS, "SingleSignOnService") {
		binding := sso.attrValue("Binding")
		loc := strings.TrimSpace(sso.attrValue("Location"))
		if loc == "" {
			continue
		}
		if strings.Contains(binding, "HTTP-Redirect") {
			ssoURL = loc
			break
		}
		if ssoURL == "" {
			ssoURL = loc
		}
	}
	for _, certNode := range root.findAll(xmlDSigNS, "X509Certificate") {
		raw := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(certNode.innerText())
		if raw == "" {
			continue
		}
		der, derr := base64.StdEncoding.DecodeString(raw)
		if derr != nil {
			continue
		}
		certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
		break
	}
	if entityID == "" && ssoURL == "" && certPEM == "" {
		return "", "", "", errors.New("could not extract EntityID, SSO URL, or X509Certificate from metadata XML")
	}
	return entityID, ssoURL, certPEM, nil
}

// BuildSAMLSPMetadata generates a standards-compliant SAML 2.0 SP EntityDescriptor XML document.
func BuildSAMLSPMetadata(spEntityID, acsURL string) string {
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<md:EntityDescriptor xmlns:md="%s" entityID="%s">
  <md:SPSSODescriptor AuthnRequestsSigned="false" WantAssertionsSigned="true" protocolSupportEnumeration="%s">
    <md:NameIDFormat>urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress</md:NameIDFormat>
    <md:AssertionConsumerService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="%s" index="0" isDefault="true"/>
  </md:SPSSODescriptor>
</md:EntityDescriptor>`, samlMetadataNS, esc(spEntityID), samlProtocolNS, esc(acsURL))
}

// BuildSAMLAuthnRequestURL builds a SAML 2.0 HTTP-Redirect AuthnRequest URL and returns (requestID, redirectURL, err).
func BuildSAMLAuthnRequestURL(cfg domain.SAMLConfig, spEntityID, acsURL, relayState string) (string, string, error) {
	ssoURL := strings.TrimSpace(cfg.IdPSSOURL)
	if ssoURL == "" {
		return "", "", fmt.Errorf("%w: SAML idp_sso_url is required", domain.ErrValidation)
	}
	reqID := "id_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	issueInstant := time.Now().UTC().Format(time.RFC3339)

	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	authnXML := fmt.Sprintf(
		`<samlp:AuthnRequest xmlns:samlp="%s" xmlns:saml="%s" ID="%s" Version="2.0" IssueInstant="%s" Destination="%s" AssertionConsumerServiceURL="%s" ProtocolBinding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"><saml:Issuer>%s</saml:Issuer></samlp:AuthnRequest>`,
		samlProtocolNS, samlAssertionNS, reqID, issueInstant, esc(ssoURL), esc(acsURL), esc(spEntityID),
	)

	var deflated bytes.Buffer
	w, err := flate.NewWriter(&deflated, flate.DefaultCompression)
	if err != nil {
		return "", "", err
	}
	if _, err := w.Write([]byte(authnXML)); err != nil {
		return "", "", err
	}
	if err := w.Close(); err != nil {
		return "", "", err
	}
	encoded := base64.StdEncoding.EncodeToString(deflated.Bytes())

	u, err := url.Parse(ssoURL)
	if err != nil {
		return "", "", err
	}
	q := u.Query()
	q.Set("SAMLRequest", encoded)
	if relayState != "" {
		q.Set("RelayState", relayState)
	}
	u.RawQuery = q.Encode()
	return reqID, u.String(), nil
}

// ValidateSAMLResponse cryptographically verifies a Base64-encoded SAMLResponse using the IdP X.509 certificate,
// checks status, audience, and conditions timestamps, and extracts identity strictly from the verified signed subtree.
func ValidateSAMLResponse(rawB64 string, cfg domain.SAMLConfig, expectedSPEntityID string, now time.Time) (SAMLIdentity, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cert, err := ParseX509CertPEM(cfg.IdPCertPEM)
	if err != nil {
		return SAMLIdentity{}, fmt.Errorf("invalid configured IdP certificate: %w", err)
	}
	rawXML, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawB64))
	if err != nil {
		return SAMLIdentity{}, fmt.Errorf("decode SAMLResponse base64: %w", err)
	}
	root, err := parseXMLTree(rawXML)
	if err != nil {
		return SAMLIdentity{}, err
	}

	// Verify enveloped XML-DSig and operate strictly on the verified signed element (prevents XSW attacks).
	signedElem, err := VerifyEnvelopedXMLSignature(root, cert)
	if err != nil {
		return SAMLIdentity{}, fmt.Errorf("SAML signature verification failed: %w", err)
	}
	if signedElem != root {
		return SAMLIdentity{}, errors.New("SAML Response root element must be the signed element")
	}

	var assertion *xmlNode
	inResponseTo := ""
	responseID := ""
	switch signedElem.Name.Local {
	case "Response":
		if st := signedElem.findAll(samlProtocolNS, "StatusCode"); len(st) > 0 {
			val := st[0].attrValue("Value")
			if val != "" && !strings.HasSuffix(val, ":Success") {
				return SAMLIdentity{}, fmt.Errorf("SAML authentication failed: %s", val)
			}
		}
		assertions := signedElem.findAll(samlAssertionNS, "Assertion")
		if len(assertions) != 1 {
			return SAMLIdentity{}, fmt.Errorf("expected exactly 1 SAML Assertion, got %d", len(assertions))
		}
		assertion = assertions[0]
		inResponseTo = strings.TrimSpace(signedElem.attrValue("InResponseTo"))
		responseID = strings.TrimSpace(signedElem.attrValue("ID"))
	case "Assertion":
		assertion = signedElem
	default:
		return SAMLIdentity{}, fmt.Errorf("unexpected signed SAML element %q", signedElem.Name.Local)
	}

	// Verify Conditions timestamps (+60s skew) and AudienceRestriction
	var replayExpiry time.Time
	recordExpiry := func(t time.Time) {
		if replayExpiry.IsZero() || t.Before(replayExpiry) {
			replayExpiry = t
		}
	}
	cond := assertion.findChild(samlAssertionNS, "Conditions")
	if cond != nil {
		if nb := strings.TrimSpace(cond.attrValue("NotBefore")); nb != "" {
			t, perr := time.Parse(time.RFC3339, nb)
			if perr == nil && now.Add(60*time.Second).Before(t) {
				return SAMLIdentity{}, errors.New("SAML assertion is not yet valid (NotBefore)")
			}
		}
		if noa := strings.TrimSpace(cond.attrValue("NotOnOrAfter")); noa != "" {
			t, perr := time.Parse(time.RFC3339, noa)
			if perr != nil {
				return SAMLIdentity{}, errors.New("SAML Conditions NotOnOrAfter is not a valid timestamp")
			}
			recordExpiry(t)
			if !now.Add(-60 * time.Second).Before(t) {
				return SAMLIdentity{}, errors.New("SAML assertion has expired (NotOnOrAfter)")
			}
		}
	}
	if expectedSPEntityID != "" {
		if cond == nil {
			return SAMLIdentity{}, errors.New("SAML assertion is missing Conditions")
		}
		auds := cond.findAll(samlAssertionNS, "Audience")
		if len(auds) == 0 {
			return SAMLIdentity{}, errors.New("SAML assertion is missing AudienceRestriction")
		}
		matched := false
		for _, a := range auds {
			if strings.TrimSpace(a.innerText()) == expectedSPEntityID {
				matched = true
				break
			}
		}
		if !matched {
			return SAMLIdentity{}, errors.New("SAML AudienceRestriction mismatch")
		}
	}

	// Check SubjectConfirmationData InResponseTo / Recipient / NotOnOrAfter
	acsURL := strings.TrimRight(strings.TrimSpace(cfg.ACSURL), "/")
	recipientMatched := false
	if subj := assertion.findChild(samlAssertionNS, "Subject"); subj != nil {
		for _, scd := range subj.findAll(samlAssertionNS, "SubjectConfirmationData") {
			if irt := strings.TrimSpace(scd.attrValue("InResponseTo")); irt != "" && inResponseTo == "" {
				inResponseTo = irt
			}
			if recipient := strings.TrimSpace(scd.attrValue("Recipient")); recipient != "" {
				if acsURL != "" && strings.TrimRight(recipient, "/") != acsURL {
					return SAMLIdentity{}, errors.New("SAML SubjectConfirmationData Recipient mismatch")
				}
				recipientMatched = true
			}
			if noa := strings.TrimSpace(scd.attrValue("NotOnOrAfter")); noa != "" {
				t, perr := time.Parse(time.RFC3339, noa)
				if perr != nil {
					return SAMLIdentity{}, errors.New("SAML SubjectConfirmationData NotOnOrAfter is not a valid timestamp")
				}
				recordExpiry(t)
				if !now.Add(-60 * time.Second).Before(t) {
					return SAMLIdentity{}, errors.New("SAML SubjectConfirmationData has expired")
				}
			}
		}
	}
	if acsURL != "" && !recipientMatched {
		return SAMLIdentity{}, errors.New("SAML SubjectConfirmationData Recipient is missing")
	}
	if replayExpiry.IsZero() {
		return SAMLIdentity{}, errors.New("SAML assertion has no NotOnOrAfter validity bound")
	}

	var nameID string
	if subj := assertion.findChild(samlAssertionNS, "Subject"); subj != nil {
		if nid := subj.findChild(samlAssertionNS, "NameID"); nid != nil {
			nameID = strings.TrimSpace(nid.innerText())
		}
	}

	attrs := map[string]string{}
	for _, attr := range assertion.findAll(samlAssertionNS, "Attribute") {
		name := strings.TrimSpace(attr.attrValue("Name"))
		friendly := strings.TrimSpace(attr.attrValue("FriendlyName"))
		if valNode := attr.findChild(samlAssertionNS, "AttributeValue"); valNode != nil {
			v := strings.TrimSpace(valNode.innerText())
			if name != "" && v != "" {
				attrs[strings.ToLower(name)] = v
			}
			if friendly != "" && v != "" {
				attrs[strings.ToLower(friendly)] = v
			}
		}
	}

	lookupAttr := func(candidates ...string) string {
		for _, c := range candidates {
			c = strings.ToLower(strings.TrimSpace(c))
			if c == "" {
				continue
			}
			if v, ok := attrs[c]; ok && v != "" {
				return v
			}
		}
		return ""
	}

	email := strings.ToLower(lookupAttr(
		cfg.AttrEmail,
		"email",
		"mail",
		"emailaddress",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress",
	))
	if email == "" && strings.Contains(nameID, "@") {
		email = strings.ToLower(nameID)
	}
	if email == "" {
		return SAMLIdentity{}, errors.New("SAML assertion did not contain an email attribute or email NameID")
	}

	displayName := lookupAttr(
		cfg.AttrName,
		"displayname",
		"name",
		"cn",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name",
	)
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}

	subject := nameID
	if subject == "" {
		subject = email
	}

	issuer := ""
	if issNode := assertion.findChild(samlAssertionNS, "Issuer"); issNode != nil {
		issuer = strings.TrimSpace(issNode.innerText())
	}
	if issuer == "" {
		if issNode := signedElem.findChild(samlAssertionNS, "Issuer"); issNode != nil {
			issuer = strings.TrimSpace(issNode.innerText())
		}
	}
	assertionID := strings.TrimSpace(assertion.attrValue("ID"))
	emailVerified := false
	if v := lookupAttr("emailverified", "email_verified", "http://axschema.org/contact/emailVerified", "urn:oid:1.2.840.113549.1.9.1"); v != "" {
		emailVerified = strings.EqualFold(v, "true") || v == "1" || strings.EqualFold(v, "yes")
	}
	return SAMLIdentity{
		Subject:       subject,
		Email:         email,
		DisplayName:   displayName,
		InResponseTo:  inResponseTo,
		Issuer:        issuer,
		ResponseID:    responseID,
		AssertionID:   assertionID,
		EmailVerified: emailVerified,
		ExpiresAt:     replayExpiry,
	}, nil
}

// TestSAMLConfig validates the configured SAML IdP metadata/SSO URL and X.509 certificate.
func TestSAMLConfig(cfg domain.SAMLConfig) SAMLTestResult {
	res := SAMLTestResult{
		IdPEntityID: strings.TrimSpace(cfg.IdPEntityID),
		IdPSSOURL:   strings.TrimSpace(cfg.IdPSSOURL),
	}
	certPEM := strings.TrimSpace(cfg.IdPCertPEM)
	if strings.TrimSpace(cfg.IdPMetadataXML) != "" && (res.IdPEntityID == "" || res.IdPSSOURL == "" || certPEM == "") {
		eid, sso, pemStr, err := ParseSAMLIdPMetadata(cfg.IdPMetadataXML)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		if res.IdPEntityID == "" {
			res.IdPEntityID = eid
		}
		if res.IdPSSOURL == "" {
			res.IdPSSOURL = sso
		}
		if certPEM == "" {
			certPEM = pemStr
		}
	}
	if res.IdPSSOURL == "" {
		res.Error = "IdP SSO URL is missing"
		return res
	}
	u, err := url.Parse(res.IdPSSOURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		res.Error = "IdP SSO URL must be a valid http/https URL"
		return res
	}
	cert, err := ParseX509CertPEM(certPEM)
	if err != nil {
		res.Error = "Invalid IdP X.509 certificate: " + err.Error()
		return res
	}
	res.CertSubject = cert.Subject.String()
	res.CertNotBefore = cert.NotBefore.UTC().Format(time.RFC3339)
	res.CertNotAfter = cert.NotAfter.UTC().Format(time.RFC3339)
	if time.Now().UTC().After(cert.NotAfter) {
		res.Error = "IdP X.509 certificate has expired"
		return res
	}
	res.Valid = true
	return res
}
