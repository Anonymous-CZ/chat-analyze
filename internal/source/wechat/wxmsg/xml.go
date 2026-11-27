// Package wxmsg 提供微信消息内容的解析工具：轻量 XML 树与类型映射。
//
// 用标准库 encoding/xml 手写一个小树，替代源项目的 etree 依赖：
// 微信的 appmsg/sysmsg 结构固定且只需「按路径取文本/属性」，
// 引入第三方 XML 库不值得。
package wxmsg

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Node 是解析后的一棵 XML 树。
type Node struct {
	Name     string
	Attrs    map[string]string
	Text     string
	Children []*Node
}

// Parse 解析一段 XML 文本，返回根节点。
//
// 微信内容里常有未转义的 & 与非法字符，遇到解析错误时返回已构建的部分树，
// 让调用方仍能取到前几个字段，而不是整条消息变成空白。
func Parse(data string) (*Node, error) {
	data = strings.TrimSpace(data)
	if data == "" {
		return nil, io.ErrUnexpectedEOF
	}
	dec := xml.NewDecoder(strings.NewReader(data))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity

	var stack []*Node
	var root *Node
	var lastErr error

	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			lastErr = err
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &Node{Name: t.Name.Local, Attrs: make(map[string]string, len(t.Attr))}
			for _, a := range t.Attr {
				n.Attrs[a.Name.Local] = a.Value
			}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		}
	}
	return root, lastErr
}

// Find 按 "/msg/appmsg/type" 形式的绝对路径查找节点。
//
// 路径首段必须等于根节点名；以 "/" 开头时忽略根节点匹配，
// 便于同时兼容 "/msg/img" 与 "msg/img"。
func (n *Node) Find(path string) *Node {
	if n == nil {
		return nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return nil
	}
	if parts[0] == n.Name {
		parts = parts[1:]
	}
	cur := n
	for _, p := range parts {
		if cur == nil {
			return nil
		}
		var next *Node
		for _, c := range cur.Children {
			if c.Name == p {
				next = c
				break
			}
		}
		cur = next
	}
	return cur
}

// Text 返回节点文本（去空白）。
func (n *Node) TextValue() string {
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.Text)
}

// Attr 返回属性值，缺失时返回空串。
func (n *Node) Attr(name string) string {
	if n == nil {
		return ""
	}
	return n.Attrs[name]
}

// Select 返回同名直接子节点。
func (n *Node) Select(name string) []*Node {
	if n == nil {
		return nil
	}
	var out []*Node
	for _, c := range n.Children {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

// InnerText 递归拼接所有后代文本，用于兜底展示（避免把 XML 标签暴露给用户）。
func (n *Node) InnerText() string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(*Node)
	walk = func(x *Node) {
		if s := strings.TrimSpace(x.Text); s != "" {
			sb.WriteString(s)
		}
		for _, c := range x.Children {
			walk(c)
		}
	}
	for _, c := range n.Children {
		walk(c)
	}
	return strings.TrimSpace(sb.String())
}

// Val 是 Find + TextValue 的快捷方式。
func (n *Node) Val(path string) string { return n.Find(path).TextValue() }

// Attribute 是 Find + Attr 的快捷方式。
func (n *Node) Attribute(path, name string) string {
	return n.Find(path).Attr(name)
}
