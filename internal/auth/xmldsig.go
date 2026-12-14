package auth

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const xmlDSigNS = "http://www.w3.org/2000/09/xmldsig#"

type xmlNode struct {
	Name       xml.Name
	Attrs      []xml.Attr
	Children   []*xmlNode
	Text       string
	Parent     *xmlNode
	RawNSDecls map[string]string // prefix -> uri declared directly on this element
}

func parseXMLTree(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var root *xmlNode
	var stack []*xmlNode

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			node := &xmlNode{
				Name:       t.Name,
				RawNSDecls: map[string]string{},
			}
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" {
					node.RawNSDecls[a.Name.Local] = a.Value
				} else if a.Name.Space == "" && a.Name.Local == "xmlns" {
					node.RawNSDecls[""] = a.Value
				} else {
					node.Attrs = append(node.Attrs, a)
				}
			}
			if len(stack) == 0 {
				root = node
			} else {
				parent := stack[len(stack)-1]
				node.Parent = parent
				parent.Children = append(parent.Children, node)
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, &xmlNode{Text: string(t), Parent: parent})
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if root == nil {
		return nil, errors.New("empty xml document")
	}
	return root, nil
}

func (n *xmlNode) attrValue(local string) string {
	for _, a := range n.Attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func (n *xmlNode) innerText() string {
	var b strings.Builder
	for _, c := range n.Children {
		if c.Name.Local == "" {
			b.WriteString(c.Text)
		} else {
			b.WriteString(c.innerText())
		}
	}
	return b.String()
}

func (n *xmlNode) findChild(ns, local string) *xmlNode {
	for _, c := range n.Children {
		if c.Name.Local == local && (ns == "" || c.Name.Space == ns) {
			return c
		}
	}
	return nil
}

func (n *xmlNode) findAll(ns, local string) []*xmlNode {
	var out []*xmlNode
	var walk func(*xmlNode)
	walk = func(cur *xmlNode) {
		if cur.Name.Local == local && (ns == "" || cur.Name.Space == ns) {
			out = append(out, cur)
		}
		for _, c := range cur.Children {
			if c.Name.Local != "" {
				walk(c)
			}
		}
	}
	walk(n)
	return out
}

func (n *xmlNode) findByID(id string) []*xmlNode {
	var out []*xmlNode
	var walk func(*xmlNode)
	walk = func(cur *xmlNode) {
		if cur.Name.Local != "" && cur.attrValue("ID") == id {
			out = append(out, cur)
		}
		for _, c := range cur.Children {
			if c.Name.Local != "" {
				walk(c)
			}
		}
	}
	walk(n)
	return out
}

// collectInScopeNS walks ancestors from root to node to map URI -> preferred prefix and prefix -> URI.
func collectInScopeNS(n *xmlNode) (prefixToURI map[string]string, uriToPrefix map[string]string) {
	chain := []*xmlNode{}
	for cur := n; cur != nil; cur = cur.Parent {
		chain = append(chain, cur)
	}
	prefixToURI = map[string]string{}
	for i := len(chain) - 1; i >= 0; i-- {
		for p, u := range chain[i].RawNSDecls {
			prefixToURI[p] = u
		}
	}
	uriToPrefix = map[string]string{}
	prefixes := make([]string, 0, len(prefixToURI))
	for p := range prefixToURI {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		u := prefixToURI[p]
		if _, exists := uriToPrefix[u]; !exists {
			uriToPrefix[u] = p
		}
	}
	return prefixToURI, uriToPrefix
}

// canonicalizeExcC14N renders Exclusive XML Canonicalization (http://www.w3.org/2001/10/xml-exc-c14n#),
// optionally omitting a specific enveloped Signature node.
func canonicalizeExcC14N(target *xmlNode, skipNode *xmlNode, inclusivePrefixes []string) []byte {
	var buf bytes.Buffer
	inScopeP2U, _ := collectInScopeNS(target)
	incSet := map[string]bool{}
	for _, p := range inclusivePrefixes {
		if p != "" {
			incSet[p] = true
		}
	}
	renderExcNode(&buf, target, skipNode, map[string]string{}, inScopeP2U, incSet)
	return buf.Bytes()
}

func renderExcNode(buf *bytes.Buffer, n, skip *xmlNode, renderedNS, ancestorP2U map[string]string, incPrefixes map[string]bool) {
	if n == skip {
		return
	}
	if n.Name.Local == "" {
		writeCanonicalText(buf, n.Text)
		return
	}

	curP2U := make(map[string]string, len(ancestorP2U)+len(n.RawNSDecls))
	for k, v := range ancestorP2U {
		curP2U[k] = v
	}
	for k, v := range n.RawNSDecls {
		curP2U[k] = v
	}

	resolvePrefix := func(uri string) string {
		if uri == "" {
			return ""
		}
		if uri == "http://www.w3.org/XML/1998/namespace" {
			return "xml"
		}
		// Prefer default namespace "" if mapped to this URI on this element or in scope
		if curP2U[""] == uri {
			return ""
		}
		// Find lexicographically smallest prefix mapped to this URI
		var best string
		found := false
		for p, u := range curP2U {
			if p != "" && u == uri {
				if !found || p < best {
					best = p
					found = true
				}
			}
		}
		return best
	}

	elemPrefix := resolvePrefix(n.Name.Space)
	tagName := n.Name.Local
	if elemPrefix != "" {
		tagName = elemPrefix + ":" + n.Name.Local
	}

	// Visibly utilized prefixes: element's own prefix + prefixed attributes + inclusive prefixes present in scope.
	utilized := map[string]string{}
	if n.Name.Space != "" {
		utilized[elemPrefix] = n.Name.Space
	} else if curP2U[""] == "" && renderedNS[""] != "" {
		utilized[""] = ""
	}
	for _, a := range n.Attrs {
		if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/XML/1998/namespace" {
			ap := resolvePrefix(a.Name.Space)
			if ap != "" {
				utilized[ap] = a.Name.Space
			}
		}
	}
	for p := range incPrefixes {
		if u, ok := curP2U[p]; ok {
			utilized[p] = u
		}
	}

	// Emit namespace declarations that differ from already-rendered ancestor declarations.
	nextRendered := make(map[string]string, len(renderedNS)+len(utilized))
	for k, v := range renderedNS {
		nextRendered[k] = v
	}
	type nsDecl struct{ prefix, uri string }
	var decls []nsDecl
	for p, u := range utilized {
		if prev, ok := renderedNS[p]; !ok || prev != u {
			if p == "" && u == "" && !ok {
				continue
			}
			decls = append(decls, nsDecl{prefix: p, uri: u})
			nextRendered[p] = u
		}
	}
	sort.Slice(decls, func(i, j int) bool {
		return decls[i].prefix < decls[j].prefix
	})

	// Sort attributes by (namespace URI, local name) per C14N.
	attrs := append([]xml.Attr(nil), n.Attrs...)
	sort.Slice(attrs, func(i, j int) bool {
		if attrs[i].Name.Space != attrs[j].Name.Space {
			return attrs[i].Name.Space < attrs[j].Name.Space
		}
		return attrs[i].Name.Local < attrs[j].Name.Local
	})

	buf.WriteByte('<')
	buf.WriteString(tagName)
	for _, d := range decls {
		if d.prefix == "" {
			buf.WriteString(` xmlns="`)
		} else {
			buf.WriteString(` xmlns:` + d.prefix + `="`)
		}
		writeCanonicalAttr(buf, d.uri)
		buf.WriteByte('"')
	}
	for _, a := range attrs {
		attrName := a.Name.Local
		if a.Name.Space != "" {
			ap := resolvePrefix(a.Name.Space)
			if ap != "" {
				attrName = ap + ":" + a.Name.Local
			}
		}
		buf.WriteByte(' ')
		buf.WriteString(attrName)
		buf.WriteString(`="`)
		writeCanonicalAttr(buf, a.Value)
		buf.WriteByte('"')
	}
	buf.WriteByte('>')
	for _, c := range n.Children {
		renderExcNode(buf, c, skip, nextRendered, curP2U, incPrefixes)
	}
	buf.WriteString("</")
	buf.WriteString(tagName)
	buf.WriteByte('>')
}

func writeCanonicalText(buf *bytes.Buffer, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		case '\r':
			buf.WriteString("&#xD;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

func writeCanonicalAttr(buf *bytes.Buffer, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf.WriteString("&amp;")
		case '<':
			buf.WriteString("&lt;")
		case '"':
			buf.WriteString("&quot;")
		case '\t':
			buf.WriteString("&#x9;")
		case '\n':
			buf.WriteString("&#xA;")
		case '\r':
			buf.WriteString("&#xD;")
		default:
			buf.WriteByte(s[i])
		}
	}
}

// ParseX509CertPEM parses a PEM-encoded or raw base64 DER X.509 certificate.
func ParseX509CertPEM(raw string) (*x509.Certificate, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("X.509 certificate is empty")
	}
	if strings.Contains(trimmed, "BEGIN CERTIFICATE") {
		block, _ := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, errors.New("invalid PEM certificate block")
		}
		return x509.ParseCertificate(block.Bytes)
	}
	cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(trimmed)
	der, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("decode base64 certificate: %w", err)
	}
	return x509.ParseCertificate(der)
}

func digestAlgToHash(uri string) (crypto.Hash, error) {
	switch strings.TrimSpace(uri) {
	case "http://www.w3.org/2001/04/xmlenc#sha256":
		return crypto.SHA256, nil
	case "http://www.w3.org/2001/04/xmldsig-more#sha384":
		return crypto.SHA384, nil
	case "http://www.w3.org/2001/04/xmlenc#sha512":
		return crypto.SHA512, nil
	case "http://www.w3.org/2000/09/xmldsig#sha1":
		return crypto.SHA1, nil
	default:
		return 0, fmt.Errorf("unsupported digest method: %s", uri)
	}
}

func sigAlgToHash(uri string) (crypto.Hash, error) {
	switch strings.TrimSpace(uri) {
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256":
		return crypto.SHA256, nil
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha384":
		return crypto.SHA384, nil
	case "http://www.w3.org/2001/04/xmldsig-more#rsa-sha512":
		return crypto.SHA512, nil
	case "http://www.w3.org/2000/09/xmldsig#rsa-sha1":
		return crypto.SHA1, nil
	default:
		return 0, fmt.Errorf("unsupported signature method: %s", uri)
	}
}

// VerifyEnvelopedXMLSignature verifies an enveloped XML-DSig <ds:Signature> on root or one of its direct
// Assertion children against cert, returning the exact verified xmlNode (anti-XSW protection).
func VerifyEnvelopedXMLSignature(root *xmlNode, cert *x509.Certificate) (*xmlNode, error) {
	pubKey, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("IdP certificate must use an RSA public key")
	}

	sigs := root.findAll(xmlDSigNS, "Signature")
	if len(sigs) == 0 {
		return nil, errors.New("SAML response contains no XML signature")
	}

	var lastErr error
	for _, sig := range sigs {
		signedElem, err := verifySingleSignature(root, sig, pubKey)
		if err == nil {
			return signedElem, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no valid XML signature found")
}

func verifySingleSignature(root, sig *xmlNode, pubKey *rsa.PublicKey) (*xmlNode, error) {
	signedInfo := sig.findChild(xmlDSigNS, "SignedInfo")
	if signedInfo == nil {
		return nil, errors.New("missing SignedInfo")
	}
	sigValNode := sig.findChild(xmlDSigNS, "SignatureValue")
	if sigValNode == nil {
		return nil, errors.New("missing SignatureValue")
	}
	sigMethodNode := signedInfo.findChild(xmlDSigNS, "SignatureMethod")
	if sigMethodNode == nil {
		return nil, errors.New("missing SignatureMethod")
	}
	sigHash, err := sigAlgToHash(sigMethodNode.attrValue("Algorithm"))
	if err != nil {
		return nil, err
	}

	// Verify SignatureValue over canonicalized SignedInfo
	c14nSignedInfo := canonicalizeExcC14N(signedInfo, nil, nil)
	sigValB64 := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(sigValNode.innerText())
	sigBytes, err := base64.StdEncoding.DecodeString(sigValB64)
	if err != nil {
		return nil, fmt.Errorf("decode SignatureValue: %w", err)
	}
	sh := sigHash.New()
	_, _ = sh.Write(c14nSignedInfo)
	if err := rsa.VerifyPKCS1v15(pubKey, sigHash, sh.Sum(nil), sigBytes); err != nil {
		return nil, fmt.Errorf("XML signature cryptographic verification failed: %w", err)
	}

	// Verify Reference DigestValue and ensure target ID is unique in document (anti-XSW)
	ref := signedInfo.findChild(xmlDSigNS, "Reference")
	if ref == nil {
		return nil, errors.New("missing Reference in SignedInfo")
	}
	uri := strings.TrimSpace(ref.attrValue("URI"))
	var target *xmlNode
	if uri == "" {
		target = sig.Parent
	} else if strings.HasPrefix(uri, "#") {
		refID := uri[1:]
		matches := root.findByID(refID)
		if len(matches) != 1 {
			return nil, fmt.Errorf("XML reference ID %q matched %d elements (expected 1)", refID, len(matches))
		}
		target = matches[0]
		if target != sig.Parent {
			return nil, errors.New("enveloped signature must reside directly inside referenced element")
		}
	} else {
		return nil, fmt.Errorf("unsupported Reference URI %q", uri)
	}

	var incPrefixes []string
	if transforms := ref.findChild(xmlDSigNS, "Transforms"); transforms != nil {
		for _, tr := range transforms.findAll(xmlDSigNS, "Transform") {
			if inc := tr.findChild("http://www.w3.org/2001/10/xml-exc-c14n#", "InclusiveNamespaces"); inc != nil {
				if pl := strings.TrimSpace(inc.attrValue("PrefixList")); pl != "" {
					incPrefixes = append(incPrefixes, strings.Fields(pl)...)
				}
			}
		}
	}

	digestMethod := ref.findChild(xmlDSigNS, "DigestMethod")
	digestValNode := ref.findChild(xmlDSigNS, "DigestValue")
	if digestMethod == nil || digestValNode == nil {
		return nil, errors.New("missing DigestMethod or DigestValue")
	}
	dHash, err := digestAlgToHash(digestMethod.attrValue("Algorithm"))
	if err != nil {
		return nil, err
	}

	c14nTarget := canonicalizeExcC14N(target, sig, incPrefixes)
	dh := dHash.New()
	_, _ = dh.Write(c14nTarget)
	actualDigest := base64.StdEncoding.EncodeToString(dh.Sum(nil))
	expectedDigest := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(digestValNode.innerText())
	if actualDigest != expectedDigest {
		return nil, errors.New("XML reference digest mismatch")
	}

	return target, nil
}

// SignSAMLElementRSA attaches an enveloped RSA-SHA256 <ds:Signature> to an XML document's root element.
// Useful for building cryptographically signed SAML responses in tests and verification.
func SignSAMLElementRSA(xmlDoc []byte, refID string, priv *rsa.PrivateKey) ([]byte, error) {
	root, err := parseXMLTree(xmlDoc)
	if err != nil {
		return nil, err
	}
	c14nTarget := canonicalizeExcC14N(root, nil, nil)
	h := crypto.SHA256.New()
	_, _ = h.Write(c14nTarget)
	digestB64 := base64.StdEncoding.EncodeToString(h.Sum(nil))

	signedInfoXML := fmt.Sprintf(
		`<ds:SignedInfo xmlns:ds="%s"><ds:CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"></ds:CanonicalizationMethod><ds:SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"></ds:SignatureMethod><ds:Reference URI="#%s"><ds:Transforms><ds:Transform Algorithm="http://www.w3.org/2000/09/xmldsig#enveloped-signature"></ds:Transform><ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"></ds:Transform></ds:Transforms><ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"></ds:DigestMethod><ds:DigestValue>%s</ds:DigestValue></ds:Reference></ds:SignedInfo>`,
		xmlDSigNS, refID, digestB64,
	)
	siNode, err := parseXMLTree([]byte(signedInfoXML))
	if err != nil {
		return nil, err
	}
	c14nSI := canonicalizeExcC14N(siNode, nil, nil)
	sh := crypto.SHA256.New()
	_, _ = sh.Write(c14nSI)
	sigBytes, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sh.Sum(nil))
	if err != nil {
		return nil, err
	}
	sigB64 := base64.StdEncoding.EncodeToString(sigBytes)

	sigBlock := fmt.Sprintf(
		`<ds:Signature xmlns:ds="%s">%s<ds:SignatureValue>%s</ds:SignatureValue></ds:Signature>`,
		xmlDSigNS, signedInfoXML, sigB64,
	)

	// Insert <ds:Signature> right before the closing root tag
	raw := string(xmlDoc)
	lastClose := strings.LastIndex(raw, "</")
	if lastClose < 0 {
		return nil, errors.New("malformed xml document")
	}
	return []byte(raw[:lastClose] + sigBlock + raw[lastClose:]), nil
}
